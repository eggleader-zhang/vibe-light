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
      zcode: { hooksInstalled: false, pathMismatch: false, configPath: '', commands: [] },
    },
  }
  const status: StatusSnapshot = {
    deviceId: info.deviceId, deviceName: info.deviceName, serverTime: 1, online: true, state: 'idle',
    counts: { waiting: 0, running: 0, idle: 0 }, agents: [], updatedAt: 1, lastReportAt: 1,
    connected: true, lastLatencyMs: 8, lastError: '', relayUrl: info.relayUrl,
  }
  const probe: ConnectionResult = { ok: true, normalizedRelayUrl: info.relayUrl, endpoint: '', statusCode: 200, latencyMs: 8, error: '' }
  const input: SetupInput = { relayUrl: info.relayUrl + '/API/v1/', token: '', deviceId: '', deviceName: '工作机', dshSessionsDir: '', zcodeConfigPath: '' }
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
  assert.deepEqual(order, ['探测', '保存', '检测', 'codex', 'antigravity', '检测', '启动', '就绪', '自启', '检测'])
  assert.deepEqual(installs, [['codex', { enableCodexFeature: true }], ['antigravity', { enableCodexFeature: false }]])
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
  await runtime.configure(input)
  assert.deepEqual(installs.map(([name]) => name), ['antigravity'])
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
