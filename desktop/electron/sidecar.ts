import { spawn } from 'node:child_process'
import type { ChildProcess } from 'node:child_process'
import { createHash } from 'node:crypto'
import { constants, createReadStream } from 'node:fs'
import { access, chmod, copyFile, mkdir, rename, rm, stat } from 'node:fs/promises'
import { homedir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { createInterface } from 'node:readline'
import { StatusPipe } from './status-pipe.ts'
import { setTimeout as delay } from 'node:timers/promises'
import { redactLog, stableBinaryPath } from '../shared/helpers.ts'
import type { AntigravityStatus, ConfigPayload, ConfigSummary, ConnectionResult, HookOptions, HooksResult,
  HookTarget, Inspection, LogSource, StatusSnapshot } from '../shared/types.ts'

interface SidecarOptions {
  appPath: string
  resourcesPath: string
  packaged: boolean
  log: (source: LogSource, text: string) => void
  onDaemonExit: (message: string) => void
}
async function isFile(path: string) {
  try { return (await stat(path)).isFile() }
  catch (error) { if ((error as NodeJS.ErrnoException).code === 'ENOENT') return false; throw error }
}
async function digest(path: string) {
  const hash = createHash('sha256')
  for await (const chunk of createReadStream(path)) hash.update(chunk)
  return hash.digest('hex')
}
function usageStatus(status: AntigravityStatus): AntigravityStatus {
  // Go 在未登录、尚未探测或无错误时会省略空字符串。
  return { ...status, cliPath: status.cliPath ?? '', cliVersion: status.cliVersion ?? '',
    authStatus: status.authStatus ?? '', accountEmail: status.accountEmail ?? '', accountId: status.accountId ?? '',
    lastError: redactLog(status.lastError ?? '') }
}
const retryDelays = [1000, 2000, 5000, 10000]
export const managedHarnesses = ['codex', 'antigravity', 'claude'] as const

export class Sidecar {
  readonly stablePath: string
  private options: SidecarOptions
  private child: ChildProcess | null = null
  private supportsStatusPipe = false
  private statusPipe?: StatusPipe
  private closed: Promise<void> = Promise.resolve()
  private retry?: NodeJS.Timeout
  private failures = 0
  private wanted = false
  private disposed = false
  private commands = new Set<ChildProcess>()
  private lastExit = ''
  constructor(options: SidecarOptions, stablePath = stableBinaryPath(process.platform, homedir(), process.env.LOCALAPPDATA)) {
    this.options = options
    this.stablePath = stablePath
  }

  get managing() { return this.wanted }

  private async source() {
    const platform = process.platform === 'darwin' ? 'mac' : process.platform === 'win32' ? 'win' : 'linux'
    const folder = platform + '-' + process.arch
    const name = process.platform === 'win32' ? 'vibe-agent.exe' : 'vibe-agent'
    const { appPath, resourcesPath, packaged } = this.options
    const candidates = packaged
      ? [join(resourcesPath, 'bin', name), join(resourcesPath, 'bin', folder, name),
          join(resourcesPath, 'resources', 'bin', folder, name), join(appPath, 'resources', 'bin', folder, name)]
      : [process.env.VIBE_AGENT_BIN, join(appPath, 'resources', 'bin', folder, name),
          join(appPath, 'resources', 'bin', process.platform + '-' + process.arch, name), this.stablePath]
    for (const path of candidates) if (path && await isFile(path)) return resolve(path)
    throw new Error(packaged ? '安装包缺少本机代理，请重新安装 Vibe Light。'
      : '找不到本机代理，请准备 resources/bin/' + folder + '/' + name + ' 或设置 VIBE_AGENT_BIN。')
  }

  async synchronize(): Promise<Inspection> {
    const source = await this.source()
    const target = this.stablePath
    const exists = await isFile(target)
    let restart = false
    try {
      if (source !== target && (!exists || (await digest(source)) !== (await digest(target)))) {
        restart = this.wanted
        await this.pause()
        await mkdir(dirname(target), { recursive: true, mode: 0o700 })
        const temporary = target + '.tmp.' + process.pid
        try {
          await copyFile(source, temporary, constants.COPYFILE_EXCL)
          if (process.platform !== 'win32') await chmod(temporary, 0o755)
          await rename(temporary, target)
        } finally { await rm(temporary, { force: true }) }
        this.options.log('应用', '已同步稳定路径上的代理二进制。')
      } else if (process.platform !== 'win32') {
        try { await access(target, constants.X_OK) } catch { await chmod(target, 0o755) }
      }
      let result = await this.inspect()
      let repaired = false
      for (const key of managedHarnesses) {
        const hook = result.harnesses[key]
        if (hook.hooksInstalled && hook.pathMismatch) {
          // 只刷新路径，保留用户现有的 Codex 功能开关。
          await this.installHarness(key)
          this.options.log('应用', '已刷新 ' + key + ' 的 Hook 路径。')
          repaired = true
        }
      }
      if (repaired) result = await this.inspect()
      return result
    } finally {
      if (restart && !this.disposed) await this.resume()
    }
  }

  private json<T>(args: string[], payload?: ConfigPayload): Promise<T> {
    if (this.disposed) return Promise.reject(new Error('应用正在退出。'))
    return new Promise((resolveResult, reject) => {
      const child = spawn(this.stablePath, args, { windowsHide: true, stdio: ['pipe', 'pipe', 'pipe'] })
      this.commands.add(child)
      const out: Buffer[] = [], err: Buffer[] = []
      let received = 0
      let failure = ''
      const terminate = (reason: string) => { failure = reason; child.kill('SIGKILL') }
      const timeoutMs = args[0] === 'status' ? 3500 : args[0] === 'antigravity-sync' ? 26000 : 12000
      const timeout = setTimeout(() => terminate('代理命令执行超时。'), timeoutMs)
      const collect = (chunks: Buffer[], chunk: Buffer) => {
        received += chunk.length
        if (received <= 2 * 1024 * 1024) chunks.push(chunk)
        else if (!failure) terminate('代理响应超过大小限制。')
      }
      child.stdout.on('data', (chunk: Buffer) => collect(out, chunk))
      child.stderr.on('data', (chunk: Buffer) => collect(err, chunk))
      child.once('error', error => { failure = '无法执行本机代理：' + error.message })
      child.stdin.on('error', (error: NodeJS.ErrnoException) => {
        if (error.code !== 'EPIPE' && !failure) terminate('无法向代理传入配置。')
      })
      child.once('close', (code, signal) => {
        clearTimeout(timeout)
        this.commands.delete(child)
        const stderr = Buffer.concat(err).toString('utf8').trim()
        let data
        try { data = JSON.parse(Buffer.concat(out).toString('utf8')) } catch { /* 非零退出时可能仅有标准错误。 */ }
        if (!failure && code === 0 && data && (data.ok !== false || args[0] === 'test-connection')) {
          resolveResult(data as T)
          return
        }
        const parts = [failure, typeof data?.error === 'string' ? data.error : '', stderr].filter(Boolean)
        if (!parts.length) parts.push(code === 0 ? '代理返回了无效的 JSON。' : '代理异常退出（' + (signal ?? code) + '）。')
        reject(new Error(redactLog([...new Set(parts)].join('\n'), payload?.token, payload?.agyProxyUrl)))
      })
      child.stdin.end(payload ? JSON.stringify(payload) : undefined)
    })
  }

  async inspect() {
    const result = await this.json<Inspection>(['inspect', '--json', '--binary', this.stablePath])
    this.supportsStatusPipe = result.statusStdio === true
    return result
  }
  testConnection(payload: Pick<ConfigPayload, 'relayUrl' | 'token' | 'deviceId' | 'deviceName'>) {
    return this.json<ConnectionResult>(['test-connection', '--stdin-json'], payload)
  }
  saveConfig(payload: ConfigPayload) {
    return this.json<ConfigSummary & { ok: true }>(['config-save', '--stdin-json'], payload)
  }
  installHarness(target: HookTarget, opts: HookOptions = {}) {
    return this.json<HooksResult>(['install', target, '--binary', this.stablePath,
      ...(opts.enableCodexFeature ? ['--enable-codex-feature'] : []), '--json'])
  }
  uninstallHarness(target: HookTarget) {
    return this.json<HooksResult>(['uninstall', target, '--json'])
  }
  async getStatus() {
    const status = this.statusPipe
      ? await this.statusPipe.read()
      : await this.json<StatusSnapshot>(['status', '--json'])
    if (status.antigravity) status.antigravity = usageStatus(status.antigravity)
    status.lastError = redactLog(status.lastError ?? '')
    return status
  }
  async syncAntigravityUsage(): Promise<AntigravityStatus> {
    return usageStatus(await this.json<AntigravityStatus>(['antigravity-sync', '--json']))
  }

  private start(): Promise<void> {
    if (!this.wanted || this.disposed || this.child) return Promise.resolve()
    const started = Date.now()
    const args = this.supportsStatusPipe ? ['daemon', '--status-stdio'] : ['daemon']
    const child = spawn(this.stablePath, args, { windowsHide: true, stdio: ['pipe', 'pipe', 'pipe'] })
    this.child = child
    this.lastExit = ''
    if (this.supportsStatusPipe) this.statusPipe = new StatusPipe(child.stdin, child.stdout)
    else child.stdin.end()
    for (const [stream, source] of [[child.stdout, '代理输出'], [child.stderr, '代理错误']] as const) {
      if (this.statusPipe && stream === child.stdout) continue
      const lines = createInterface({ input: stream, crlfDelay: Infinity })
      lines.on('line', line => {
        const message = redactLog(line)
        this.options.log(source, message)
        if (source === '代理错误') this.lastExit = message
      })
    }
    this.closed = new Promise(done => child.once('close', (code, signal) => {
      this.statusPipe?.close()
      this.statusPipe = undefined
      this.child = null
      done()
      if (!this.wanted || this.disposed) return
      if (Date.now() - started >= 30000) this.failures = 0
      const wait = retryDelays[Math.min(this.failures++, retryDelays.length - 1)]
      const reason = this.lastExit || '后台代理已退出（' + (signal ?? code) + '）。'
      this.lastExit = reason
      this.options.log('应用', reason + ' 将在 ' + wait / 1000 + ' 秒后重启。')
      this.options.onDaemonExit(reason)
      this.retry = setTimeout(() => {
        this.retry = undefined
        void this.start().catch(() => { /* 关闭事件统一安排下次重试。 */ })
      }, wait)
    }))
    return new Promise((ready, reject) => {
      child.once('spawn', () => { this.options.log('应用', '后台代理已启动。'); ready() })
      child.once('error', error => { this.lastExit = '后台代理启动失败：' + error.message; reject(new Error(this.lastExit)) })
    })
  }

  async resume() {
    if (this.disposed) throw new Error('应用正在退出。')
    if (this.wanted && this.child) return
    clearTimeout(this.retry)
    this.retry = undefined
    this.wanted = true
    this.failures = 0
    await this.start()
  }

  async waitReady() {
    const deadline = Date.now() + 6000
    let reason = ''
    do {
      if (!this.child || this.disposed) break
      try { return await this.getStatus() } catch (error) { reason = String((error as Error).message) }
      await delay(120)
    } while (Date.now() < deadline)
    throw new Error(this.lastExit || reason || '后台代理尚未就绪。')
  }

  async pause() {
    this.wanted = false
    clearTimeout(this.retry)
    this.retry = undefined
    const child = this.child
    if (!child) return
    this.statusPipe?.close()
    const force = setTimeout(() => child.kill('SIGKILL'), 3000)
    let deadline: NodeJS.Timeout | undefined
    try {
      child.kill('SIGTERM')
      await Promise.race([this.closed, new Promise<never>((_resolve, reject) => {
        deadline = setTimeout(() => reject(new Error('后台代理未能在时限内退出。')), 7000)
      })])
    } finally { clearTimeout(force); clearTimeout(deadline) }
    this.options.log('应用', '后台代理已停止。')
  }

  async dispose() {
    this.disposed = true
    // 让已经开始的配置合并和 Hook 写入安全收尾，命令自身仍有执行时限。
    const pending = [...this.commands].map(child => new Promise<void>(done => child.once('close', () => done())))
    await Promise.all([this.pause(), ...pending])
  }
}
