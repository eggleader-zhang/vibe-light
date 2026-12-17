import { hostname } from 'node:os'
import { join } from 'node:path'
import { normalizeRelayUrl, redactLog } from '../shared/helpers.ts'
import { isSafeReleaseUrl, normalizeMirrorUrl, UpdateError } from '../shared/update.ts'
import type { ConfigPayload, DesktopSnapshot, Harness, Inspection, SetupInput, SetupProgress, UpdateSettingsInput } from '../shared/types.ts'
import { LogBuffer } from './logs.ts'
import { managedHarnesses, Sidecar } from './sidecar.ts'
import { PreferenceStore } from './store.ts'
import { Updater } from './updater.ts'

interface DesktopPaths {
  appPath: string
  resourcesPath: string
  packaged: boolean
  userData: string
  version: string
  vibeUpdateRepo?: string
  vibeReleaseTag?: string
}
interface UpdateHost {
  openExternal(url: string): Promise<void>
  openPath?(path: string): Promise<string>
  reveal(path: string): void
  quit(): void
}

interface LoginItems {
  read(): Promise<boolean>
  write(enabled: boolean): Promise<void>
}

export function errorText(error: unknown) {
  return redactLog(error instanceof Error ? error.message : String(error))
}

function antigravityConfig(input: SetupInput, before: Inspection): ConfigPayload {
  const { antigravityUsageEnabled, agyBinPath, agyProxyUrl } = input
  const patch: ConfigPayload = {}
  if (antigravityUsageEnabled !== undefined) {
    if (typeof antigravityUsageEnabled !== 'boolean') throw new Error('余量同步开关状态无效。')
    patch.antigravityUsageEnabled = antigravityUsageEnabled
  }
  if (agyBinPath !== undefined) {
    if (typeof agyBinPath !== 'string' || /[\0\r\n]/.test(agyBinPath)) throw new Error('agy 可执行路径无效。')
    patch.agyBinPath = agyBinPath.trim()
  }
  if (agyProxyUrl !== undefined) {
    if (typeof agyProxyUrl !== 'string') throw new Error('agy 专用代理地址无效。')
    const proxy = agyProxyUrl.trim()
    // 摘要会用 ***@ 或 [已脱敏] 隐藏凭据，也会省略路径和查询串。原样回传时保留磁盘原文。
    if (proxy && proxy === before.agyProxyUrl) return patch
    if (proxy.includes('[已脱敏]') || proxy.includes('://***@')) {
      throw new Error('修改 agy 专用代理时，请重新输入完整地址和凭据。')
    }
    if (proxy && (!/^[a-z][\w+.-]*:\/\/[^/?#]/i.test(proxy) || /[\s\\\0]/.test(proxy) ||
      !URL.canParse(proxy) || !new URL(proxy).hostname)) {
      throw new Error('请填写包含协议和主机名的 agy 专用代理地址。')
    }
    patch.agyProxyUrl = proxy
  }
  return patch
}

export class Controller {
  readonly logs = new LogBuffer()
  readonly store: PreferenceStore
  readonly agent: Sidecar
  readonly updater: Updater
  readonly state: DesktopSnapshot
  onChange: () => void = () => {}
  private timer?: NodeJS.Timeout
  private updateTimer?: NodeJS.Timeout
  private host?: UpdateHost
  private polling = false
  private epoch = 0
  private closing = false
  private pausedForUpdate = false
  private login: LoginItems

  constructor(paths: DesktopPaths, login: LoginItems, host?: UpdateHost) {
    this.login = login
    this.host = host
    const currentTag = paths.vibeReleaseTag?.trim()
    this.store = new PreferenceStore(paths.userData, message => this.log(message), currentTag)
    this.updater = new Updater({ currentTag, repo: paths.vibeUpdateRepo, version: paths.version, packaged: paths.packaged,
      downloadDir: join(paths.userData, 'updates'), getSettings: () => this.store.value,
      onChange: () => this.changed(), log: message => this.log(message), quit: host?.quit, reveal: host?.reveal,
      openPath: host?.openPath,
      beforeInstall: async () => {
        if (!this.agent.managing) return
        this.pausedForUpdate = true
        await this.agent.pause()
        this.state.status = null
        this.changed()
      },
    })
    this.state = {
      revision: 0, version: paths.version, hostname: hostname(), prefs: this.store.value, update: this.updater.state,
      inspection: null, status: null, error: '', statusError: '', autostart: false, busy: false, progress: null,
    }
    this.agent = new Sidecar({ ...paths, log: (source, text) => this.logs.add(source, text),
      onDaemonExit: message => {
        this.epoch++
        this.state.status = null
        this.state.statusError = message
        this.changed()
      },
    })
  }

  get configured() { return Boolean(this.state.inspection?.hasToken && this.state.inspection.relayUrl) }
  private changed() {
    this.state.prefs = this.store.value
    this.state.revision++
    if (!this.closing) this.onChange()
  }
  private log(message: string) { this.logs.add('应用', message) }

  private async operation<T>(work: () => Promise<T>): Promise<T> {
    if (this.closing || this.state.update.phase === 'installing') throw new Error('应用正在退出。')
    if (this.state.busy) throw new Error('上一项操作仍在进行，请稍候。')
    this.state.busy = true
    this.epoch++
    this.changed()
    try { return await work() } catch (error) {
      if (!(error instanceof UpdateError)) this.log(errorText(error))
      throw error
    } finally { this.state.busy = false; this.changed() }
  }

  private async poll() {
    if (this.polling || this.closing || this.state.busy || this.store.value.paused || !this.configured) return
    const epoch = this.epoch
    this.polling = true
    try {
      const status = await this.agent.getStatus()
      if (epoch !== this.epoch) return
      this.state.status = status
      this.state.statusError = status.lastError
    } catch (error) {
      if (epoch !== this.epoch) return
      const message = errorText(error)
      if (message !== this.state.statusError) this.log(message)
      this.state.status = null
      this.state.statusError = message
    } finally {
      this.polling = false
      if (epoch === this.epoch) this.changed()
    }
  }

  private async launch(inspection: Inspection) {
    if (!this.agent.managing && inspection.daemonRunning) {
      throw new Error('已有独立运行的本机代理。请先停止该代理，再重新检测以启用桌面托管。')
    }
    await this.agent.resume()
    this.state.status = await this.agent.waitReady()
    this.state.statusError = this.state.status.lastError
  }

  async initialize() {
    try { await this.refresh() } catch { /* 检测错误随快照展示，设置页仍可重试。 */ }
    if (this.closing) return
    this.timer = setInterval(() => void this.poll(), 2000)
    this.updateTimer = setTimeout(() => {
      if (!this.closing && this.state.update.phase === 'idle') void this.updater.checkForUpdates({ silent: true })
    }, 15000)
    this.updateTimer.unref()
  }

  checkUpdate() { return this.updater.checkForUpdates() }
  downloadUpdate() { return this.updater.downloadUpdate() }
  async installUpdate() {
    if (this.state.busy) throw new Error('请等待当前操作完成后再安装。')
    return this.operation(async () => {
      try { await this.updater.installUpdate() } catch (error) {
        if (this.pausedForUpdate && !this.closing) {
          try { await this.agent.resume() } catch (restartError) {
            this.log('安装更新失败后无法恢复后台代理。' + errorText(restartError))
          }
        }
        throw error
      } finally { this.pausedForUpdate = false }
    })
  }
  revealUpdateFile() { return this.updater.revealUpdateFile() }
  async openReleasePage() {
    const { releaseUrl, repo } = this.state.update
    if (!this.host || !isSafeReleaseUrl(releaseUrl, repo)) throw new Error('发布页地址无效。')
    await this.host.openExternal(releaseUrl)
  }
  async saveUpdateSettings(input: UpdateSettingsInput) {
    if (this.closing || this.updater.busy) throw new Error('更新操作进行中，请稍后保存。')
    if (!input || (input.updateSource !== 'github' && input.updateSource !== 'mirror') ||
      typeof input.updateMirrorUrl !== 'string' || typeof input.includePrerelease !== 'boolean') {
      throw new Error('更新设置格式无效。')
    }
    const { updateSource, includePrerelease } = input
    const updateMirrorUrl = normalizeMirrorUrl(input.updateMirrorUrl)
    const changedChannel = includePrerelease !== this.store.value.includePrerelease
    this.store.update({ updateSource, updateMirrorUrl, includePrerelease })
    if (changedChannel) this.updater.reset()
    else this.changed()
  }

  refresh() {
    return this.operation(async () => {
      try {
        const inspection = await this.agent.synchronize()
        this.state.inspection = inspection
        if (this.configured && !this.store.value.paused) await this.launch(inspection)
        this.state.autostart = await this.login.read()
        this.state.error = ''
        this.log('已重新检测本机环境。')
      } catch (error) { this.state.error = errorText(error); throw error }
    })
  }

  configure(input: SetupInput) {
    return this.operation(async () => {
      const progress = (step: SetupProgress['step'], message: string) => {
        this.state.progress = { step, phase: 'working', message }
        this.changed()
      }
      progress(0, '正在验证公网连通性')
      let restoreReporting = false
      try {
        if (!input || !['relayUrl', 'token', 'deviceName', 'deviceId', 'dshSessionsDir']
          .every(key => typeof input[key as keyof SetupInput] === 'string')) throw new Error('连接配置格式无效。')
        const relayUrl = normalizeRelayUrl(input.relayUrl)
        const before = this.state.inspection ?? await this.agent.synchronize()
        const usage = antigravityConfig(input, before)
        const deviceName = input.deviceName.trim()
        if (!deviceName) throw new Error('请填写设备名称。')
        const token = input.token.trim()
        if (!token && !before.hasToken) throw new Error('请填写访问令牌。')
        const connection = { relayUrl, deviceName, deviceId: input.deviceId.trim() || before.defaultDeviceId, ...(token ? { token } : {}) }
        const probe = await this.agent.testConnection(connection)
        if (!probe.ok) throw new Error(redactLog(probe.error || '公网连通性验证失败。', token))
        progress(0, '连接成功，正在保存配置')
        const { ok: _ok, ...saved } = await this.agent.saveConfig({ ...connection, dshSessionsDir: input.dshSessionsDir.trim(), ...usage })
        this.state.inspection = { ...before, ...saved, configExists: true }
        restoreReporting = this.agent.managing
        if (restoreReporting) {
          await this.agent.pause()
          this.state.status = null
        }
        this.log('连接验证通过，延迟 ' + probe.latencyMs + ' 毫秒。已保存连接配置。')
        progress(1, '正在检测本机智能体')
        let inspection = await this.agent.inspect()
        this.state.inspection = inspection
        for (const key of managedHarnesses) {
          if (!inspection.harnesses[key].detected) continue
          const name = { codex: 'Codex', antigravity: 'Antigravity', claude: 'Claude Code (CLI)' }[key]
          progress(1, '正在配置 ' + name + ' Hooks')
          await this.agent.installHarness(key, { enableCodexFeature: key === 'codex' })
          this.log('已适配 ' + name + '。')
        }
        progress(2, '正在启动后台代理')
        inspection = await this.agent.inspect()
        this.state.inspection = inspection
        await this.launch(inspection)
        restoreReporting = false
        this.store.update({ paused: false })
        progress(2, '正在开启开机自启')
        let loginError = ''
        try { await this.changeAutostart(true) } catch (error) {
          loginError = '连接已就绪，开机自启需要处理。' + errorText(error)
          this.log(loginError)
        }
        this.store.update({ onboardingCompleted: true })
        this.state.inspection = await this.agent.inspect()
        this.state.error = loginError
        this.state.progress = { step: 2, phase: loginError ? 'failed' : 'complete', message: loginError || '配置完成' }
        this.log('连接与自动适配已完成。')
      } catch (error) {
        const message = redactLog(errorText(error), typeof input?.token === 'string' ? input.token.trim() : undefined,
          typeof input?.agyProxyUrl === 'string' ? input.agyProxyUrl : undefined)
        this.state.progress = { step: this.state.progress?.step ?? 0, phase: 'failed', message }
        // 重新配置的局部失败不应让原先托管的设备永久停报。
        if (restoreReporting && !this.closing && !this.agent.managing) {
          try { await this.agent.resume() } catch (restartError) { this.log(errorText(restartError)) }
        }
        throw new Error(message)
      }
    })
  }

  private async changeAutostart(enabled: boolean) {
    await this.login.write(enabled)
    this.state.autostart = await this.login.read()
    if (this.state.autostart !== enabled) throw new Error('系统尚未更新开机自启设置，请检查系统的登录项权限。')
    this.log(enabled ? '已开启开机自启。' : '已关闭开机自启。')
  }
  setAutostart(enabled: boolean) { return this.operation(async () => {
    await this.changeAutostart(enabled)
    this.state.error = ''
  }) }

  setPaused(paused: boolean) {
    return this.operation(async () => {
      if (!this.configured) throw new Error('请先完成连接设置。')
      if (paused) {
        if (!this.agent.managing && (await this.agent.inspect()).daemonRunning) {
          throw new Error('当前代理由其他程序启动，请在该程序中暂停上报。')
        }
        this.store.update({ paused: true })
        await this.agent.pause()
        this.state.status = null
        this.state.statusError = ''
      } else {
        try {
          await this.launch(await this.agent.inspect())
          this.store.update({ paused: false })
        } catch (error) {
          if (this.store.value.paused) await this.agent.pause()
          throw error
        }
      }
      this.state.error = ''
      this.log(paused ? '已暂停上报。' : '已恢复上报。')
    })
  }

  setHarness(harness: Harness, enabled: boolean) {
    return this.operation(async () => {
      try {
        if (harness === 'dsh') {
          await this.agent.saveConfig({ dshSessionsDir: enabled ? '' : 'off' })
          if (!this.store.value.paused) {
            await this.agent.pause()
            const inspection = await this.agent.inspect()
            this.state.inspection = inspection
            await this.launch(inspection)
          }
        } else {
          if (!managedHarnesses.includes(harness)) throw new Error('不支持的智能体。')
          if (enabled) await this.agent.installHarness(harness, { enableCodexFeature: harness === 'codex' })
          else await this.agent.uninstallHarness(harness)
        }
      } finally {
        // Hook 文件和功能开关可能只更新了一项，以磁盘状态刷新徽章。
        try { this.state.inspection = await this.agent.inspect() } catch (error) {
          this.state.error = '无法刷新智能体状态。' + errorText(error)
          this.log(this.state.error)
        }
      }
      this.log((enabled ? '已开启 ' : '已关闭 ') + harness + ' 适配。')
    })
  }

  setAntigravityUsage(enabled: boolean) {
    return this.operation(async () => {
      await this.agent.saveConfig({ antigravityUsageEnabled: enabled })
      const inspection = await this.agent.inspect()
      this.state.inspection = inspection
      if (this.store.value.paused || !inspection.daemonRunning) {
        this.state.status = null
      } else if (this.agent.managing) {
        await this.agent.pause()
        this.state.status = null
        await this.agent.resume()
        this.state.status = await this.agent.waitReady()
      } else {
        this.state.status = await this.agent.getStatus()
      }
      this.state.statusError = this.state.status?.lastError ?? ''
      this.log((enabled ? '已开启' : '已关闭') + ' Antigravity 余量同步。')
    })
  }

  syncAntigravityUsage() {
    return this.operation(async () => {
      if (!this.configured) throw new Error('请先完成连接设置。')
      if (this.store.value.paused) throw new Error('已暂停上报，请先恢复上报。')
      // 托管进程退出时会清空快照。独立进程可能已退出，需现场确认。
      if (!this.agent.managing || !this.state.status) {
        this.state.inspection = await this.agent.inspect()
        if (!this.state.inspection.daemonRunning) throw new Error('后台代理未运行，请先重新检测。')
      }
      const antigravity = await this.agent.syncAntigravityUsage()
      const status = this.state.status ?? await this.agent.getStatus()
      this.state.status = { ...status, antigravity }
      this.state.statusError = status.lastError
    })
  }

  async dispose() {
    this.closing = true
    this.epoch++
    clearInterval(this.timer)
    clearTimeout(this.updateTimer)
    await Promise.all([this.agent.dispose(), this.updater.dispose()])
  }
}
