import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import type { ConfigSummary, ConnectionResult, HooksResult, Inspection } from '../shared/types.ts'

const platform = process.platform === 'win32' ? 'win' : process.platform === 'darwin' ? 'mac' : 'linux'
const agent = join(process.cwd(), 'resources', 'bin', platform + '-' + process.arch, platform === 'win' ? 'vibe-agent.exe' : 'vibe-agent')
test('实际 Go 代理的配置合并、检测、安装、路径漂移及卸载契约', { skip: !existsSync(agent) && '本机二进制尚未准备' }, t => {
  const work = join(process.cwd(), '.work')
  mkdirSync(work, { recursive: true })
  const root = mkdtempSync(join(work, 'go-contract-'))
  t.after(() => rmSync(root, { recursive: true, force: true }))
  const config = join(root, 'agent.json')
  const dirs = ['--codex-dir', join(root, 'codex'), '--gemini-dir', join(root, 'gemini'), '--zcode-config', join(root, 'zcode.json')]
  const env = { ...process.env }
  for (const key of Object.keys(env)) if (key.startsWith('VIBE_')) delete env[key]
  env.DSH_HOME = join(root, 'dsh')
  function call<T>(args: string[], input?: object) {
    const result = spawnSync(agent, ['--config', config, ...args], { env, encoding: 'utf8', windowsHide: true, timeout: 5000,
      input: input && JSON.stringify(input) })
    assert.equal(result.status, 0, result.stderr)
    assert.doesNotMatch(result.stdout + result.stderr, /private-contract-fixture/)
    return JSON.parse(result.stdout) as T
  }
  const secret = 'private-contract-fixture'
  const saved = call<ConfigSummary>(['config-save', '--stdin-json'], { token: secret, relayUrl: 'http://localhost:8080/p/API/v1///',
    deviceName: '契约测试', socketPath: join(root, 'agent.sock'), dshSessionsDir: 'off' })
  assert.equal(saved.relayUrl, 'http://localhost:8080/p')
  assert.equal(saved.hasToken, true)
  assert.ok(!('token' in saved))
  assert.equal(call<ConfigSummary>(['config-save', '--stdin-json'], { dshSessionsDir: '' }).hasToken, true)
  const probe = call<ConnectionResult>(['test-connection', '--stdin-json'], { token: '' })
  assert.deepEqual(Object.keys(probe).sort(), ['ok', 'error', 'endpoint', 'normalizedRelayUrl', 'latencyMs', 'statusCode'].sort())
  assert.equal(probe.ok, false)
  const inspect = (binary = agent) => call<Inspection>(['inspect', '--json', '--binary', binary, ...dirs])
  let snapshot = inspect()
  const events = snapshot.harnesses.zcode.commands
  assert.deepEqual(events.map(row => row.event), ['SessionStart', 'UserPromptSubmit', 'PreToolUse', 'PermissionRequest', 'PostToolUse', 'PostToolUseFailure', 'Stop'])
  for (const row of events) { assert.ok(row.command.includes(agent)); assert.ok(row.command.includes('--event ' + row.event)) }
  assert.equal(snapshot.harnesses.codex.detected, false)
  const result = call<HooksResult>(['install', '--all', '--binary', agent, '--enable-codex-feature', ...dirs, '--json'])
  assert.deepEqual(result.results.map(row => row.harness), ['codex', 'antigravity'])
  call<HooksResult>(['install', 'zcode', '--binary', agent, ...dirs, '--json'])
  snapshot = inspect()
  assert.equal(snapshot.harnesses.codex.featureHooksEnabled, true)
  assert.equal(snapshot.harnesses.antigravity.hooksInstalled, true)
  assert.equal(snapshot.harnesses.zcode.hooksInstalled, true)
  assert.equal(inspect(join(root, 'other agent')).harnesses.codex.pathMismatch, true)
  call<HooksResult>(['uninstall', '--all', ...dirs, '--json'])
  assert.equal(inspect().harnesses.zcode.hooksInstalled, false)
  assert.equal(JSON.parse(readFileSync(config, 'utf8')).token, secret)
})
