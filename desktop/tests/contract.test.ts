import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { test } from 'node:test'
import type { ConfigSummary, ConnectionResult, HooksResult, Inspection } from '../shared/types.ts'

const platform = process.platform === 'win32' ? 'win' : process.platform === 'darwin' ? 'mac' : 'linux'
const agent = process.env.VIBE_AGENT_BIN ? resolve(process.env.VIBE_AGENT_BIN)
  : join(process.cwd(), 'resources', 'bin', platform + '-' + process.arch, platform === 'win' ? 'vibe-agent.exe' : 'vibe-agent')
test('实际 Go 代理的配置合并、检测、安装、路径漂移及卸载契约', { skip: !existsSync(agent) && '本机二进制尚未准备' }, t => {
  const work = join(process.cwd(), '.work')
  mkdirSync(work, { recursive: true })
  const root = mkdtempSync(join(work, 'go-contract-'))
  t.after(() => rmSync(root, { recursive: true, force: true }))
  const config = join(root, 'agent.json')
  const claude = join(root, 'claude')
  const settings = join(claude, 'settings.json')
  const dirs = ['--codex-dir', join(root, 'codex'), '--gemini-dir', join(root, 'gemini'), '--claude-dir', claude]
  const env = { ...process.env }
  for (const key of Object.keys(env)) if (key.startsWith('VIBE_')) delete env[key]
  env.HOME = env.USERPROFILE = root
  env.CLAUDE_CONFIG_DIR = claude
  env.DSH_HOME = join(root, 'dsh')
  function call<T>(args: string[], input?: object) {
    const result = spawnSync(agent, ['--config', config, ...args], { env, encoding: 'utf8', windowsHide: true, timeout: 5000,
      input: input && JSON.stringify(input) })
    assert.equal(result.status, 0, result.stderr)
    assert.doesNotMatch(result.stdout + result.stderr, /private-contract-fixture|private-proxy|proxy-user/)
    return JSON.parse(result.stdout) as T
  }
  const secret = 'private-contract-fixture'
  // 显式指定测试目录中的路径，避免执行本机已经登录的 agy。
  const agyBinPath = join(root, platform === 'win' ? 'agy.exe' : 'agy')
  const agyProxyUrl = 'socks5://proxy-user:private-proxy%40pass@127.0.0.1:1080'
  const saved = call<ConfigSummary>(['config-save', '--stdin-json'], { token: secret, relayUrl: 'http://localhost:8080/p/API/v1///',
    deviceName: '契约测试', socketPath: join(root, 'agent.sock'), dshSessionsDir: 'off',
    antigravityUsageEnabled: false, agyBinPath, agyProxyUrl })
  assert.equal(saved.relayUrl, 'http://localhost:8080/p')
  assert.equal(saved.hasToken, true)
  assert.ok(!('token' in saved))
  assert.equal(call<ConfigSummary>(['config-save', '--stdin-json'], { dshSessionsDir: '' }).hasToken, true)
  const probe = call<ConnectionResult>(['test-connection', '--stdin-json'], { token: '' })
  assert.deepEqual(Object.keys(probe).sort(), ['ok', 'error', 'endpoint', 'normalizedRelayUrl', 'latencyMs', 'statusCode'].sort())
  assert.equal(probe.ok, false)
  const inspect = (binary = agent) => call<Inspection>(['inspect', '--json', '--binary', binary, ...dirs])
  let snapshot = inspect()
  if (snapshot.harnesses.antigravity.usageEnabled !== undefined || saved.antigravityUsageEnabled !== undefined) {
    assert.equal(saved.agyProxyUrl, 'socks5://***@127.0.0.1:1080')
    assert.equal(snapshot.agyProxyUrl, saved.agyProxyUrl)
    assert.equal(snapshot.agyBinPath, agyBinPath)
    assert.equal(snapshot.antigravityUsageEnabled, false)
    const cli = snapshot.harnesses.antigravity
    assert.equal(cli.cliInstalled, false)
    assert.equal(cli.cliPath, '')
    assert.equal(cli.cliVersion, '')
    assert.equal(cli.usageEnabled, false)
    assert.equal(cli.usageSupported, false)
    call<ConfigSummary>(['config-save', '--stdin-json'], { antigravityUsageEnabled: true })
    assert.equal(JSON.parse(readFileSync(config, 'utf8')).agyProxyUrl, agyProxyUrl)
    if (platform !== 'win') {
      writeFileSync(agyBinPath, '#!/bin/sh\n[ "$*" = "--version" ] && echo "agy 1.5.22"\n', { mode: 0o755 })
      const detected = inspect().harnesses.antigravity
      assert.equal(detected.cliInstalled, true)
      assert.equal(detected.cliPath, agyBinPath)
      assert.equal(detected.cliVersion, '1.5.22')
      assert.equal(detected.usageEnabled, true)
      assert.equal(detected.usageSupported, true)
    }
    call<ConfigSummary>(['config-save', '--stdin-json'], { agyProxyUrl: '' })
    assert.ok(!('agyProxyUrl' in JSON.parse(readFileSync(config, 'utf8'))))
  } else t.diagnostic('当前代理为旧版，设置 VIBE_AGENT_BIN 可验证 Antigravity 余量契约。')
  assert.deepEqual(snapshot.harnesses.claude, { detected: false, hooksInstalled: false, pathMismatch: false, hooksPath: settings })
  assert.equal(snapshot.harnesses.codex.detected, false)
  const original = { permissions: { allow: ['Read'] }, env: { CUSTOM: '保留' },
    hooks: { Notification: [{ matcher: 'idle_prompt', hooks: [{ type: 'command', command: 'user-notify' }] }] } }
  mkdirSync(claude)
  writeFileSync(settings, JSON.stringify(original))
  assert.equal(inspect().harnesses.claude.detected, true)
  const result = call<HooksResult>(['install', '--all', '--binary', agent, '--enable-codex-feature', ...dirs, '--json'])
  assert.deepEqual(result.results.map(row => row.harness), ['codex', 'antigravity', 'claude'])
  assert.equal(result.results[2].path, settings)
  const installed = JSON.parse(readFileSync(settings, 'utf8'))
  assert.deepEqual(installed.hooks.Notification[0], original.hooks.Notification[0])
  const events = ['SessionStart', 'UserPromptSubmit', 'PreToolUse', 'PermissionRequest', 'PostToolUse',
    'PostToolUseFailure', 'Stop', 'SessionEnd', 'Notification']
  assert.deepEqual(Object.keys(installed.hooks).sort(), events.sort())
  for (const event of events) {
    const groups = installed.hooks[event]
    assert.equal(groups.length, event === 'Notification' ? 2 : 1)
    const group = groups.at(-1)
    assert.equal(group.matcher, event === 'Notification' ? 'elicitation_dialog' : undefined)
    assert.equal(group.hooks.length, 1)
    const { command } = group.hooks[0]
    assert.ok(command.includes(agent) && command.includes(' hook --harness claude --event ' + event + ' '))
    assert.ok(command.includes('--vibe-agent-managed') && command.includes(saved.socketPath))
  }
  snapshot = inspect()
  assert.equal(snapshot.harnesses.codex.featureHooksEnabled, true)
  assert.equal(snapshot.harnesses.antigravity.hooksInstalled, true)
  assert.deepEqual(snapshot.harnesses.claude, { detected: true, hooksInstalled: true, pathMismatch: false, hooksPath: settings })
  const installClaude = (binary: string) => call<HooksResult>(['install', 'claude', '--binary', binary, '--json']).results[0]
  assert.equal(installClaude(agent).changed, false)
  const moved = join(root, 'other agent')
  assert.equal(inspect(moved).harnesses.codex.pathMismatch, true)
  assert.equal(inspect(moved).harnesses.claude.pathMismatch, true)
  assert.equal(installClaude(moved).changed, true)
  assert.equal(inspect(moved).harnesses.claude.pathMismatch, false)
  call<HooksResult>(['uninstall', '--all', ...dirs, '--json'])
  assert.equal(inspect().harnesses.claude.hooksInstalled, false)
  assert.deepEqual(JSON.parse(readFileSync(settings, 'utf8')), original)
  assert.equal(JSON.parse(readFileSync(config, 'utf8')).token, secret)
})
