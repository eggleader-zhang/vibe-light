import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, rmSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import type { TestContext } from 'node:test'
import { Controller } from '../electron/controller.ts'
import type { AntigravityStatus, ConfigPayload, ConnectionResult, HookOptions, Inspection, SetupInput, StatusSnapshot } from '../shared/types.ts'

const usage: AntigravityStatus = {
  enabled: true, cliInstalled: true, cliPath: '/bin/agy', cliVersion: '1.5.22', versionSupported: true,
  authStatus: 'signed_in', accountEmail: 'user@example.com', matched: true, accountId: 'test',
  lastSuccessAt: 100, lastAttemptAt: 99, lastError: '', nextSyncAt: 700,
}

function fixture(t: TestContext) {
  const work = join(process.cwd(), '.work')
  mkdirSync(work, { recursive: true })
  const userData = mkdtempSync(join(work, 'setup-'))
  const order: string[] = []
  let autostart = false
  const runtime = new Controller({ appPath: userData, resourcesPath: userData, packaged: true, userData, version: '1' },
    { read: async () => autostart, write: async value => { order.push('自启'); autostart = value } })
  t.after(async () => { await runtime.dispose(); rmSync(userData, { recursive: true, force: true }) })
  const info: Inspection = {
    configPath: '', relayUrl: 'https://relay.test', deviceId: 'studio', defaultDeviceId: 'studio',
    deviceName: '设备', defaultDeviceName: '设备', socketPath: '', dshSessionsDir: '', currentBinary: '',
    hasToken: true, configExists: true, daemonRunning: false, harnesses: {
      codex: { detected: true, hooksInstalled: false, pathMismatch: false, featureHooksEnabled: false, hooksPath: '', configPath: '' },
      antigravity: { detected: true, hooksInstalled: false, pathMismatch: false, hooksPath: '' },
      dsh: { detected: false, enabled: true, sessionsDir: '' },
      claude: { detected: true, hooksInstalled: false, pathMismatch: false, hooksPath: join(userData, 'settings.json') },
    },
  }
  const status: StatusSnapshot = {
    deviceId: info.deviceId, deviceName: info.deviceName, serverTime: 1, online: true, state: 'idle',
    counts: { waiting: 0, running: 0, idle: 0 }, agents: [], updatedAt: 1, lastReportAt: 1,
    connected: true, lastLatencyMs: 8, lastError: '', relayUrl: info.relayUrl,
  }
  const probe: ConnectionResult = { ok: true, normalizedRelayUrl: info.relayUrl, endpoint: '', statusCode: 200, latencyMs: 8, error: '' }
  const input: SetupInput = { relayUrl: info.relayUrl + '/API/v1/', token: '', deviceId: '', deviceName: '工作机', dshSessionsDir: '' }
  runtime.state.inspection = info
  const probes: ConfigPayload[] = [], saves: ConfigPayload[] = []
  t.mock.method(runtime.agent, 'testConnection', async (payload: ConfigPayload) => { order.push('探测'); probes.push(payload); return probe })
  t.mock.method(runtime.agent, 'saveConfig', async (payload: ConfigPayload) => {
    order.push('保存'); saves.push(payload)
    return { ok: true, relayUrl: info.relayUrl, deviceId: info.deviceId, deviceName: info.deviceName,
      hasToken: true, configPath: '', socketPath: '', dshSessionsDir: payload.dshSessionsDir || '' }
  })
  t.mock.method(runtime.agent, 'inspect', async () => { order.push('检测'); return info })
  const installs: [string, HookOptions][] = []
  t.mock.method(runtime.agent, 'installHarness', async (name: string, options: HookOptions) => {
    order.push(name); installs.push([name, options]); return { ok: true, results: [] }
  })
  t.mock.method(runtime.agent, 'resume', async () => { order.push('启动') })
  t.mock.method(runtime.agent, 'waitReady', async () => { order.push('就绪'); return status })
  return { runtime, input, info, status, probe, order, probes, saves, installs }
}

test('连接、保存、按检测结果适配、启动、自启依次执行，编辑时空令牌被省略', async t => {
  const { runtime, input, order, probes, saves, installs } = fixture(t)
  const steps = new Set<number>()
  runtime.onChange = () => { if (runtime.state.progress) steps.add(runtime.state.progress.step) }
  await runtime.configure(input)
  assert.deepEqual(probes, [{ relayUrl: 'https://relay.test', deviceId: 'studio', deviceName: '工作机' }])
  assert.deepEqual(saves, [{ ...probes[0], dshSessionsDir: '' }])
  assert.deepEqual(order, ['探测', '保存', '检测', 'codex', 'antigravity', 'claude', '检测', '启动', '就绪', '自启', '检测'])
  assert.deepEqual(installs, [['codex', { enableCodexFeature: true }], ['antigravity', { enableCodexFeature: false }],
    ['claude', { enableCodexFeature: false }]])
  assert.match(runtime.logs.format(), /已适配 Claude Code/)
  assert.deepEqual([...steps], [0, 1, 2])
  assert.equal(runtime.state.prefs.onboardingCompleted, true)
  assert.equal(runtime.state.progress?.phase, 'complete')
  assert.equal(runtime.state.status?.lastLatencyMs, 8)
})

test('鉴权失败即停止，后续重试跳过未检测到的智能体', async t => {
  const { runtime, input, order, probe, info, installs } = fixture(t)
  probe.ok = false
  probe.error = '设备令牌无效'
  await assert.rejects(runtime.configure(input), /设备令牌无效/)
  assert.deepEqual(order, ['探测'])
  assert.equal(runtime.state.busy, false)
  assert.equal(runtime.state.prefs.onboardingCompleted, false)
  assert.equal(runtime.state.progress?.phase, 'failed')
  probe.ok = true
  info.harnesses.codex.detected = false
  info.harnesses.claude.detected = false
  await runtime.configure(input)
  assert.deepEqual(installs.map(([name]) => name), ['antigravity'])
})

test('连接设置保留原始代理凭据，显式清空及更换地址才写入，探测中转不携带 agy 配置', async t => {
  const { runtime, input, info, probes, saves } = fixture(t)
  for (const masked of ['http://***@proxy:8080', 'socks5://***@[::1]:1080', '[已脱敏]']) {
    info.agyProxyUrl = masked
    await runtime.configure({ ...input, agyProxyUrl: ' ' + masked + ' ', agyBinPath: ' /path to/agy ', antigravityUsageEnabled: false })
    assert.deepEqual(saves.at(-1), { ...probes[0], dshSessionsDir: '', agyBinPath: '/path to/agy', antigravityUsageEnabled: false })
  }
  await runtime.configure({ ...input, agyBinPath: '', agyProxyUrl: '' })
  assert.deepEqual(saves.at(-1), { ...probes[0], dshSessionsDir: '', agyBinPath: '', agyProxyUrl: '' })
  const proxy = 'socks5://new-user:new-password@127.0.0.1:1080'
  await runtime.configure({ ...input, agyProxyUrl: ' ' + proxy, antigravityUsageEnabled: true })
  assert.deepEqual(saves.at(-1), { ...probes[0], dshSessionsDir: '', agyProxyUrl: proxy, antigravityUsageEnabled: true })
  for (const probe of probes) assert.deepEqual(probe, { relayUrl: info.relayUrl, deviceId: info.deviceId, deviceName: '工作机' })
  assert.doesNotMatch(runtime.logs.format(), /new-user|new-password/)
})

test('拒绝非法路径、代理地址和残留的脱敏占位，不向进度和日志回显凭据', async t => {
  const { runtime, input, order } = fixture(t)
  await assert.rejects(runtime.configure({ ...input, agyBinPath: 'agy\0test' }), /路径/)
  for (const agyProxyUrl of ['user:private-pass@bad', 'http://***@changed', 'http://user:private-pass@bad host']) {
    await assert.rejects(runtime.configure({ ...input, agyProxyUrl }), /代理/)
    assert.doesNotMatch(runtime.state.progress?.message ?? '', /private-pass/)
  }
  assert.deepEqual(order, [])
  assert.doesNotMatch(runtime.logs.format(), /private-pass/)
})

test('余量开关仅保存对应字段，运行中的托管代理重启并广播最新检测与状态', async t => {
  const { runtime, info, order, status, saves } = fixture(t)
  runtime.state.inspection = { ...info }
  info.daemonRunning = true
  info.antigravityUsageEnabled = true
  status.antigravity = usage
  t.mock.getter(runtime.agent, 'managing', () => true)
  t.mock.method(runtime.agent, 'pause', async () => { order.push('暂停') })
  const changes: boolean[] = []
  runtime.onChange = () => changes.push(runtime.state.busy)
  await runtime.setAntigravityUsage(true)
  assert.deepEqual(saves, [{ antigravityUsageEnabled: true }])
  assert.deepEqual(order, ['保存', '检测', '暂停', '启动', '就绪'])
  assert.equal(runtime.state.inspection.antigravityUsageEnabled, true)
  assert.deepEqual(runtime.state.status?.antigravity, usage)
  assert.deepEqual(changes, [true, false])
})

test('暂停、未运行或独立运行时切换余量同步均不接管或重启代理', async t => {
  const { runtime, info, order, status, saves } = fixture(t)
  const managing = t.mock.getter(runtime.agent, 'managing', () => true)
  t.mock.method(runtime.agent, 'pause', async () => { order.push('暂停') })
  t.mock.method(runtime.agent, 'getStatus', async () => { order.push('状态'); return status })
  info.daemonRunning = true
  runtime.store.update({ paused: true })
  await runtime.setAntigravityUsage(false)
  assert.equal(runtime.state.prefs.paused, true)
  assert.equal(runtime.state.status, null)
  runtime.store.update({ paused: false })
  info.daemonRunning = false
  await runtime.setAntigravityUsage(true)
  managing.mock.restore()
  info.daemonRunning = true
  await runtime.setAntigravityUsage(false)
  assert.deepEqual(saves, [false, true, false].map(antigravityUsageEnabled => ({ antigravityUsageEnabled })))
  assert.deepEqual(order, ['保存', '检测', '保存', '检测', '保存', '检测', '状态'])
  assert.deepEqual(runtime.state.status, status)
})

test('手动同步合并余量状态、保留会话和连接信息，拒绝并发操作', async t => {
  const { runtime, status, order } = fixture(t)
  runtime.state.status = { ...status, antigravity: { ...usage, matched: false } }
  t.mock.getter(runtime.agent, 'managing', () => true)
  const sync = t.mock.method(runtime.agent, 'syncAntigravityUsage', async () => usage)
  const first = runtime.syncAntigravityUsage()
  await assert.rejects(runtime.syncAntigravityUsage(), /上一项操作/)
  await first
  assert.equal(sync.mock.callCount(), 1)
  assert.deepEqual(order, [])
  assert.deepEqual(runtime.state.status, { ...status, antigravity: usage })
  assert.equal(runtime.state.busy, false)
  assert.ok(runtime.state.revision > 0)
})

test('同步前检查连接配置、暂停和守护进程，缺少快照时重新获取状态', async t => {
  const { runtime, info, status, order } = fixture(t)
  t.mock.method(runtime.agent, 'syncAntigravityUsage', async () => { order.push('同步'); return usage })
  t.mock.method(runtime.agent, 'getStatus', async () => { order.push('状态'); return status })
  info.hasToken = false
  await assert.rejects(runtime.syncAntigravityUsage(), /连接设置/)
  info.hasToken = true
  runtime.store.update({ paused: true })
  await assert.rejects(runtime.syncAntigravityUsage(), /暂停/)
  runtime.store.update({ paused: false })
  await assert.rejects(runtime.syncAntigravityUsage(), /未运行/)
  assert.deepEqual(order, ['检测'])
  info.daemonRunning = true
  await runtime.syncAntigravityUsage()
  assert.deepEqual(order, ['检测', '检测', '同步', '状态'])
  assert.deepEqual(runtime.state.status, { ...status, antigravity: usage })
})

test('Claude Code 开关直接管理托管 Hook，每次操作后重新检测', async t => {
  const { runtime, order, installs, saves } = fixture(t)
  t.mock.method(runtime.agent, 'uninstallHarness', async (name: string) => {
    order.push('卸载 ' + name)
    return { ok: true, results: [] }
  })
  await runtime.setHarness('claude', true)
  await runtime.setHarness('claude', false)
  assert.deepEqual(order, ['claude', '检测', '卸载 claude', '检测'])
  assert.deepEqual(installs, [['claude', { enableCodexFeature: false }]])
  assert.deepEqual(saves, [])
})

test('DeepSeek 开关仅合并会话目录，暂停期间不启动代理', async t => {
  const { runtime, order, saves } = fixture(t)
  runtime.store.update({ paused: true })
  await runtime.setHarness('dsh', false)
  await runtime.setHarness('dsh', true)
  assert.deepEqual(saves, [{ dshSessionsDir: 'off' }, { dshSessionsDir: '' }])
  assert.deepEqual(order, ['保存', '检测', '保存', '检测'])
  assert.equal(runtime.state.prefs.paused, true)
})

test('更新设置独立保存，拒绝无效地址并限制可打开的仓库发布页', async t => {
  const work = join(process.cwd(), '.work')
  mkdirSync(work, { recursive: true })
  const userData = mkdtempSync(join(work, 'update-controller-'))
  const opened: string[] = []
  const runtime = new Controller({
    appPath: userData, resourcesPath: userData, packaged: true, userData, version: '1.0.0',
    vibeReleaseTag: 'main-20261214-c278fc7', vibeUpdateRepo: 'example/app',
  }, { read: async () => false, write: async () => {} },
  { openExternal: async url => { opened.push(url) }, reveal: () => {}, quit: () => {} })
  t.after(async () => { await runtime.dispose(); rmSync(userData, { recursive: true, force: true }) })
  assert.equal(runtime.state.update.currentTag, 'main-20261214-c278fc7')
  assert.equal(runtime.state.prefs.includePrerelease, true)
  runtime.store.update({ paused: true })
  const settings = { updateSource: 'mirror', updateMirrorUrl: 'https://mirror.test', includePrerelease: false } as const
  await runtime.saveUpdateSettings(settings)
  assert.equal(runtime.state.prefs.includePrerelease, false)
  assert.equal(runtime.state.prefs.paused, true)
  await assert.rejects(runtime.saveUpdateSettings({ ...settings, updateMirrorUrl: 'http://x:y@mirror.test' }), /用户名/)
  assert.equal(runtime.state.prefs.updateMirrorUrl, 'https://mirror.test/')
  await assert.rejects(runtime.openReleasePage())
  runtime.state.update.releaseUrl = 'https://github.com/example/other/releases'
  await assert.rejects(runtime.openReleasePage())
  runtime.state.update.releaseUrl = 'https://github.com/example/app/releases/tag/v2.0.0'
  await runtime.openReleasePage()
  assert.deepEqual(opened, [runtime.state.update.releaseUrl])
})

function installFixture(t: TestContext, fail: boolean) {
  const { runtime, status, order } = fixture(t)
  runtime.state.status = status
  const managing = t.mock.getter(runtime.agent, 'managing', () => true)
  t.mock.method(runtime.agent, 'pause', async () => {
    await Promise.resolve()
    managing.mock.restore()
    order.push('暂停')
  })
  runtime.onChange = () => {
    if (runtime.state.busy && !runtime.state.status) order.push('清空状态')
  }
  t.mock.method(runtime.updater, 'installUpdate', async () => {
    order.push('校验完成')
    await runtime.updater['options'].beforeInstall?.()
    order.push('启动安装程序')
    if (fail) throw new Error('安装程序被拦截')
  })
  return { runtime, order, managing, status }
}

test('自动安装前暂停托管代理并推送空状态，不改变暂停偏好', async t => {
  const { runtime, order } = installFixture(t, false)
  await runtime.installUpdate()
  assert.deepEqual(order, ['校验完成', '暂停', '清空状态', '启动安装程序'])
  assert.equal(runtime.state.status, null)
  assert.equal(runtime.state.prefs.paused, false)
})

test('安装启动失败时恢复本次暂停的托管代理，保留原安装错误', async t => {
  const { runtime, order } = installFixture(t, true)
  await assert.rejects(runtime.installUpdate(), /安装程序被拦截/)
  assert.deepEqual(order, ['校验完成', '暂停', '清空状态', '启动安装程序', '启动'])
  assert.equal(runtime.state.busy, false)
})

test('应用正在退出时安装失败，不再恢复托管代理', async t => {
  const { runtime, order } = installFixture(t, true)
  await Promise.all([assert.rejects(runtime.installUpdate(), /安装程序被拦截/), runtime.dispose()])
  assert.ok(!order.includes('启动'))
})

test('安装失败时不接管独立代理', async t => {
  const { runtime, order, managing, status } = installFixture(t, true)
  managing.mock.restore()
  await assert.rejects(runtime.installUpdate(), /安装程序被拦截/)
  assert.deepEqual(order, ['校验完成', '启动安装程序'])
  assert.equal(runtime.state.status, status)
})

test('恢复托管代理失败时仅记录日志，不覆盖安装错误', async t => {
  const { runtime } = installFixture(t, true)
  t.mock.method(runtime.agent, 'resume', async () => { throw new Error('启动超时') })
  await assert.rejects(runtime.installUpdate(), /安装程序被拦截/)
  assert.match(runtime.logs.format(), /无法恢复后台代理.*启动超时/)
})

test('启动十五秒后只静默检查一次，提前退出时取消定时任务', async t => {
  t.mock.timers.enable({ apis: ['setTimeout', 'setInterval'] })
  const first = fixture(t).runtime, second = fixture(t).runtime
  const calls: unknown[] = []
  for (const runtime of [first, second]) {
    t.mock.method(runtime, 'refresh', async () => {})
    t.mock.method(runtime.updater, 'checkForUpdates', async (options: unknown) => { calls.push(options) })
    await runtime.initialize()
  }
  t.mock.timers.tick(14999)
  assert.equal(calls.length, 0)
  await first.dispose()
  t.mock.timers.tick(1)
  assert.deepEqual(calls, [{ silent: true }])
  t.mock.timers.tick(30000)
  assert.equal(calls.length, 1)
})
