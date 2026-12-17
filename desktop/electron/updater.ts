import { createHash, randomUUID } from 'node:crypto'
import { createReadStream, existsSync } from 'node:fs'
import { lstat, mkdir, realpath, rename, rm } from 'node:fs/promises'
import { dirname, join, resolve } from 'node:path'
import type { UpdateSettingsInput, UpdateState } from '../shared/types.ts'
import { buildMirrorUrl, compareReleaseVersion, defaultUpdateRepo, isSafeReleaseUrl, isSupportedReleaseTag,
  normalizeMirrorUrl, parseSha256Sums, pickPlatformAsset, UpdateError, validUpdateRepo } from '../shared/update.ts'
import type { ReleaseAsset } from '../shared/update.ts'
import { UpdateHttp } from './update-http.ts'
import type { HttpRequest } from './update-http.ts'
import { installPlan, prepareInstall, updateErrorDetail } from './update-install.ts'
import type { InstallEnvironment } from './update-install.ts'

export interface UpdaterOptions extends Partial<InstallEnvironment> {
  version: string
  currentTag?: string
  repo?: string
  downloadDir: string
  getSettings: () => UpdateSettingsInput
  onChange?: (state: UpdateState) => void
  beforeInstall?: () => Promise<void>
  quit?: () => void
  reveal?: (path: string) => void
  request?: HttpRequest
  arch?: string
  isWindowsInstalled?: boolean
}

interface Release {
  tag_name: string
  name?: string
  published_at?: string
  body?: string
  html_url?: string
  prerelease: boolean
  draft: boolean
  assets: ReleaseAsset[]
}
interface Candidate {
  release: Release
  asset: ReleaseAsset
  sums?: ReleaseAsset
  time: number
}

function initialState(repo: string, currentTag: string): UpdateState {
  return {
    currentTag, repo, phase: 'idle', latestTag: '', latestName: '', publishedAt: '', releaseNotes: '',
    releaseUrl: '', assetName: '', assetSize: 0, downloadedBytes: 0, totalBytes: 0, speedBytesPerSec: 0,
    usedMirror: false, downloadedPath: '', installAction: 'manual', manualHint: '', error: '', checkedAt: 0,
  }
}

function message(error: unknown): string {
  if (error instanceof UpdateError) return error.message
  const code = (error as { code?: string | number })?.code
  if (code === 'ENOSPC') return '磁盘空间不足。'
  if (code === 'EACCES' || code === 'EPERM') return '请检查文件和目录的访问权限。'
  if (code === 'ENOENT') return '找不到所需的安装文件或系统工具。'
  if (typeof code === 'number') return '系统工具执行失败，请检查安装包或手动安装。'
  if (code === 'ETIMEDOUT' || code === 'ECONNRESET') return '连接中断或超时，请稍后重试。'
  return '请检查网络连接、下载源和文件权限后重试。'
}

function text(value: unknown) { return typeof value === 'string' ? value : '' }
async function sha256(path: string, signal: AbortSignal) {
  const hash = createHash('sha256')
  for await (const chunk of createReadStream(path, { signal })) hash.update(chunk)
  return hash.digest('hex')
}

export class Updater {
  readonly state: UpdateState
  private options: UpdaterOptions
  private runtime: InstallEnvironment
  private http: UpdateHttp
  private abort = new AbortController()
  private pending?: Promise<void>
  private candidate?: Candidate
  private verified?: { path: string; hash: string }
  private directory: string

  constructor(options: UpdaterOptions) {
    this.options = options
    this.directory = resolve(options.downloadDir)
    this.runtime = {
      platform: options.platform ?? process.platform, env: options.env ?? process.env,
      execPath: options.execPath ?? process.execPath, packaged: options.packaged ?? true,
      launch: options.launch, execute: options.execute, openPath: options.openPath, log: options.log,
    }
    const repo = options.repo?.trim() || defaultUpdateRepo
    if (!validUpdateRepo(repo)) throw new UpdateError('更新仓库名称无效。')
    this.state = initialState(repo, options.currentTag?.trim() || 'v' + options.version)
    this.http = new UpdateHttp(options.version, this.runtime.env, this.abort.signal, options.request)
  }

  get busy() { return Boolean(this.pending) || this.state.phase === 'installing' }
  private set(patch: Partial<UpdateState>) {
    Object.assign(this.state, patch)
    if (!this.abort.signal.aborted) this.options.onChange?.(this.state)
  }
  reset() {
    this.candidate = undefined
    this.verified = undefined
    this.set(initialState(this.state.repo, this.state.currentTag))
  }

  private async run(label: string, work: () => Promise<void>, silent = false) {
    if (this.abort.signal.aborted) throw new UpdateError('应用正在退出。')
    if (this.busy) return
    this.pending = work()
    try {
      await this.pending
    } catch (error) {
      if (this.abort.signal.aborted) return
      const reason = label + '失败。' + message(error)
      this.options.log?.(reason)
      if (!(error instanceof UpdateError)) {
        const detail = updateErrorDetail(error)
        if (detail) this.options.log?.(label + '诊断信息：' + detail)
      }
      this.set({ phase: silent ? 'idle' : 'error', error: silent ? '' : reason,
        speedBytesPerSec: 0, downloadedPath: '', checkedAt: this.state.checkedAt || Date.now() })
      if (!silent) throw new UpdateError(reason)
    } finally { this.pending = undefined }
  }

  private mirror() {
    const settings = this.options.getSettings()
    return settings.updateSource === 'mirror' ? normalizeMirrorUrl(settings.updateMirrorUrl) : ''
  }

  private async directFirst<T>(target: string, mirror: string, load: (url: string) => Promise<T>) {
    try { return await load(target) } catch (error) {
      if (!mirror || this.abort.signal.aborted) throw error
      this.options.log?.('GitHub 直连获取更新信息失败，正在尝试镜像。' + message(error))
      return load(buildMirrorUrl(target, mirror))
    }
  }

  private select(releases: Release[]) {
    const { platform, execPath, env } = this.runtime
    const { includePrerelease } = this.options.getSettings()
    const isWindowsInstalled = this.options.isWindowsInstalled ?? (platform === 'win32' &&
      !env.PORTABLE_EXECUTABLE_FILE && existsSync(join(dirname(execPath), 'Uninstall Vibe Light.exe')))
    const modes = { isAppImage: Boolean(env.APPIMAGE?.trim()), isWindowsInstalled }
    let main: Candidate | undefined, versioned: Candidate | undefined
    for (const release of releases) {
      const tag = text(release?.tag_name).trim()
      if (!isSupportedReleaseTag(tag) || release.draft || !Array.isArray(release.assets)) continue
      const preview = tag.startsWith('main-')
      if (!includePrerelease && (release.prerelease || preview)) continue
      const assets = release.assets.filter(asset => typeof asset?.name === 'string')
      const { asset, sums } = pickPlatformAsset(assets, platform, this.options.arch ?? process.arch, modes)
      if (!asset) continue
      const candidate = { release: { ...release, tag_name: tag }, asset, sums, time: Date.parse(text(release.published_at)) || 0 }
      if (preview) {
        // 日期相同按发布时间选，时间也相同则沿用接口的先后顺序。
        const day = tag.slice(5, 13), previous = main?.release.tag_name.slice(5, 13)
        if (!main || !previous || day > previous || (day === previous && candidate.time > main.time)) main = candidate
      } else if (!versioned || compareReleaseVersion(versioned.release.tag_name, '', tag, release.prerelease) > 0) {
        versioned = candidate
      }
    }
    // 两条发布线之间没有可比的版本号，采用较晚发布的版本。
    return main && (!versioned || main.time >= versioned.time) ? main : versioned
  }

  checkForUpdates(options: { silent?: boolean } = {}) {
    return this.run('检查更新', async () => {
      this.candidate = undefined
      this.verified = undefined
      const { currentTag, repo } = this.state
      this.set({ ...initialState(repo, currentTag), phase: 'checking' })
      const api = 'https://api.github.com/repos/' + repo + '/releases?per_page=15'
      const releases = await this.directFirst(api, this.mirror(), async url => {
        const data = await this.http.text(url, 'application/vnd.github+json', 8 * 1024 * 1024)
        let parsed: unknown
        try { parsed = JSON.parse(data) } catch { throw new UpdateError('无法解析发布列表。') }
        if (!Array.isArray(parsed)) throw new UpdateError('发布列表格式无效。')
        return parsed as Release[]
      })
      const selected = this.select(releases)
      const checkedAt = Date.now()
      if (!selected || compareReleaseVersion(currentTag, this.options.version, selected.release.tag_name,
        selected.release.prerelease || selected.release.tag_name.startsWith('main-')) <= 0) {
        this.set({ phase: 'up-to-date', checkedAt })
        return
      }
      this.candidate = selected
      const { release, asset } = selected
      const { installAction, manualHint } = await installPlan(this.runtime, join(this.directory, asset.name))
      const releaseUrl = text(release.html_url)
      const assetSize = typeof asset.size === 'number' && Number.isSafeInteger(asset.size) && asset.size > 0 ? asset.size : 0
      this.set({ phase: 'available', latestTag: release.tag_name, latestName: text(release.name) || release.tag_name,
        publishedAt: text(release.published_at), releaseNotes: text(release.body),
        releaseUrl: isSafeReleaseUrl(releaseUrl, repo) ? releaseUrl :
          'https://github.com/' + repo + '/releases/tag/' + encodeURIComponent(release.tag_name),
        assetName: asset.name, assetSize, totalBytes: assetSize, installAction, manualHint, checkedAt })
    }, options.silent)
  }

  private async attempt(candidate: Candidate, mirror: string, useMirror: boolean) {
    const { release, asset, sums } = candidate
    // 镜像返回的发布信息也只能指向配置仓库中同一标签的固定文件名。
    const base = 'https://github.com/' + this.state.repo + '/releases/download/' + encodeURIComponent(release.tag_name) + '/'
    const path = join(this.directory, asset.name), temporary = path + '.' + randomUUID() + '.part'
    this.set({ phase: 'downloading', usedMirror: useMirror, downloadedBytes: 0, speedBytesPerSec: 0,
      totalBytes: this.state.assetSize, downloadedPath: '', error: '' })
    try {
      await this.http.download(buildMirrorUrl(base + asset.name, useMirror ? mirror : ''), temporary, this.state.assetSize,
        (downloadedBytes, totalBytes, speedBytesPerSec) => this.set({ downloadedBytes, totalBytes, speedBytesPerSec }))
      this.set({ phase: 'verifying', speedBytesPerSec: 0 })
      if (!sums) throw new UpdateError('发布版本缺少 SHA256SUMS.txt，无法校验安装包。')
      const content = await this.directFirst(base + sums.name, mirror, url => this.http.text(url))
      const expected = parseSha256Sums(content).get(asset.name)
      if (!expected) throw new UpdateError('校验文件 SHA256SUMS.txt 中没有此安装包的有效校验值。')
      const digest = text(asset.digest).toLowerCase()
      if (digest.startsWith('sha256:') && digest !== 'sha256:' + expected) {
        throw new UpdateError('校验文件与发布信息中的 SHA-256 不一致。')
      }
      if (await sha256(temporary, this.abort.signal) !== expected) throw new UpdateError('安装包的 SHA-256 校验不一致。')
      const { installAction, manualHint } = await installPlan(this.runtime, path)
      await rename(temporary, path)
      this.verified = { path, hash: expected }
      this.set({ phase: 'ready', downloadedPath: path, installAction, manualHint })
    } catch (error) {
      await rm(temporary, { force: true })
      throw error
    }
  }

  downloadUpdate() {
    return this.run('下载更新', async () => {
      const candidate = this.candidate
      if (!candidate || this.state.phase !== 'available') throw new UpdateError('请先检查更新。')
      const mirror = this.mirror()
      await mkdir(this.directory, { recursive: true, mode: 0o700 })
      if (!(await lstat(this.directory)).isDirectory()) throw new UpdateError('更新目录无效。')
      if (mirror) {
        try { return await this.attempt(candidate, mirror, true) }
        catch (error) {
          if (this.abort.signal.aborted) throw error
          this.options.log?.('镜像下载或校验失败，正在回退到 GitHub 直连。' + message(error))
        }
      }
      await this.attempt(candidate, mirror, false)
    })
  }

  private async checkedFile() {
    const { downloadedPath: path, assetName, phase } = this.state
    if (phase !== 'ready' || !this.verified || path !== this.verified.path || path !== join(this.directory, assetName) ||
      !(await lstat(this.directory).catch(() => null))?.isDirectory() || !(await lstat(path).catch(() => null))?.isFile() ||
      await realpath(path) !== join(await realpath(this.directory), assetName)) {
      throw new UpdateError('找不到已校验的安装包，请重新检查更新。')
    }
    return this.verified
  }

  async revealUpdateFile() {
    const file = await this.checkedFile()
    this.options.reveal?.(file.path)
  }

  async updateCommand() {
    const { path } = await this.checkedFile()
    if (!path.endsWith('.deb')) throw new UpdateError('当前安装包不需要安装命令。')
    return (await installPlan(this.runtime, path)).manualHint
  }

  installUpdate() {
    return this.run('安装更新', async () => {
      const { path, hash } = await this.checkedFile()
      const { target, installAction, manualHint } = await installPlan(this.runtime, path)
      if (installAction === 'manual') {
        this.set({ installAction, manualHint })
        this.options.reveal?.(path)
        return
      }
      if (!this.options.quit) throw new UpdateError('无法自动重启，请手动安装。')
      this.set({ phase: 'installing' })
      if (await sha256(path, this.abort.signal) !== hash) {
        await rm(path, { force: true })
        throw new UpdateError('安装包已被修改，请重新下载。')
      }
      await this.options.beforeInstall?.()
      await prepareInstall(this.runtime, path, target)
      this.options.quit()
    })
  }

  async dispose() {
    this.abort.abort()
    await this.pending?.catch(() => {})
  }
}
