import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, rmSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import type { TestContext } from 'node:test'
import { Controller } from '../electron/controller.ts'
import type { ConfigPayload, ConnectionResult, HookOptions, Inspection, SetupInput, StatusSnapshot } from '../shared/types.ts'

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
  return { runtime, input, info, probe, order, probes, saves, installs }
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
