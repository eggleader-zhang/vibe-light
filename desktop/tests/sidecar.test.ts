import assert from 'node:assert/strict'
import { copyFile, mkdir, mkdtemp, readFile, rm, stat, writeFile } from 'node:fs/promises'
import { createServer } from 'node:http'
import { dirname, join } from 'node:path'
import { test } from 'node:test'
import { setTimeout as delay } from 'node:timers/promises'
import { Sidecar } from '../electron/sidecar.ts'
import { LogBuffer } from '../electron/logs.ts'

test('托管 Go 代理连续查询状态只启动一个 daemon', {
  skip: process.platform === 'win32' || !process.env.VIBE_AGENT_BIN,
}, async t => {
  // Unix socket 的路径长度有限。隔离主目录、配置和上报端点，避免读取开发机凭据。
  const root = await mkdtemp('/tmp/vibe-pipe-')
  const server = createServer((_request, response) => response.end('{}'))
  const logs = new LogBuffer()
  const wrapper = join(root, 'wrapper')
  const agent = new Sidecar({ packaged: false, appPath: root, resourcesPath: root,
    log: (source, text) => logs.add(source, text), onDaemonExit: () => {} }, wrapper)
  t.after(async () => {
    await agent.dispose()
    await new Promise<void>(resolve => server.close(() => resolve()))
    await rm(root, { recursive: true, force: true })
  })
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve))
  const address = server.address()
  assert.ok(address && typeof address !== 'string')
  await copyFile(process.env.VIBE_AGENT_BIN!, join(root, 'agent'))
  await writeFile(join(root, 'config.json'), JSON.stringify({
    deviceName: '只读快照测试机', deviceId: 'desktop-test',
    relayUrl: 'http://127.0.0.1:' + address.port, token: 'test-report-token',
    socketPath: join(root, 'agent.sock'), dshSessionsDir: 'off', antigravityUsageEnabled: false,
  }), { mode: 0o600 })
  await writeFile(wrapper, `#!/bin/sh
cd "$(dirname "$0")" || exit 1
echo "$*" >> calls
exec env -i HOME="$PWD" PATH=/usr/bin:/bin VIBE_CONFIG="$PWD/config.json" "$PWD/agent" "$@"
`, { mode: 0o755 })
  assert.equal((await agent.inspect()).statusStdio, true)
  await agent.resume()
  assert.equal((await agent.waitReady()).deviceName, '只读快照测试机')
  for (let i = 0; i < 12; i++) assert.equal((await agent.getStatus()).deviceId, 'desktop-test')
  await agent.pause()
  const commands = (await readFile(join(root, 'calls'), 'utf8')).trim().split('\n')
  assert.deepEqual(commands, ['inspect --json --binary ' + wrapper, 'daemon --status-stdio'])
  assert.doesNotMatch(logs.format(), /test-report-token|只读快照测试机|lastLatencyMs/)
})

// 此替身只在独立目录内记录调用。Windows 的真实 exe 由契约测试直接运行。
test('同步、路径自愈、命令参数、超时退避及主动停止', { skip: process.platform === 'win32' }, async t => {
  const work = join(process.cwd(), '.work')
  await mkdir(work, { recursive: true })
  const root = await mkdtemp(join(work, 'sidecar-'))
  const source = join(root, 'bin', 'vibe-agent'), stable = join(root, 'stable', 'vibe-agent')
  const calls = join(root, 'calls'), fixed = join(root, 'fixed'), crashing = join(root, 'crashing')
  const timeoutFlag = join(root, 'timeout')
  const logs = new LogBuffer()
  const agent = new Sidecar({ packaged: true, appPath: root, resourcesPath: root,
    log: (source, text) => logs.add(source, text), onDaemonExit: () => {} }, stable)
  t.after(async () => { await agent.dispose(); await rm(root, { recursive: true, force: true }) })
  await mkdir(dirname(source))
  const fixture = `#!/usr/bin/env node
import fs from 'node:fs'
const args = process.argv.slice(2)
const command = args[0]
fs.appendFileSync(${JSON.stringify(calls)}, JSON.stringify(args) + '\\n')
if (command === 'daemon') {
  console.log('Bearer private-stream-fixture')
  console.error('VIBE_TOKEN=private-error-fixture')
  if (fs.existsSync(${JSON.stringify(crashing)})) process.exitCode = 2
  else setInterval(() => {}, 1000)
} else {
  const input = fs.readFileSync(0, 'utf8')
  const data = input ? JSON.parse(input) : {}
  if (command === 'inspect') {
    const hook = name => ({hooksInstalled: true, pathMismatch: !fs.existsSync(${JSON.stringify(fixed)} + name)})
    console.log(JSON.stringify({harnesses: {codex: hook('codex'), claude: hook('claude'),
      antigravity: {hooksInstalled: false, pathMismatch: false}}}))
  } else if (command === 'install' || command === 'uninstall') {
    if (command === 'install') fs.writeFileSync(${JSON.stringify(fixed)} + args[1], '')
    console.log('{"ok":true,"results":[]}')
  } else if (command === 'test-connection') {
    console.log(JSON.stringify({ok:false,error:'测试拒绝',statusCode:403,latencyMs:6,normalizedRelayUrl:data.relayUrl,endpoint:''}))
  } else if (command === 'config-save' && data.deviceName === '失败') {
    console.log(JSON.stringify({ok:false,error:'写入失败 ' + data.agyProxyUrl}))
    console.error('token=' + data.token)
    if (data.agyProxyUrl) {
      const proxy = new URL(data.agyProxyUrl)
      console.error(proxy.username + ':' + proxy.password + ' ' + decodeURIComponent(proxy.password))
    }
    process.exitCode = 1
  } else if (command === 'config-save') {
    console.log(JSON.stringify({ok:true,hasToken:!!data.token,deviceName:data.deviceName,dshSessionsDir:data.dshSessionsDir}))
  } else if (command === 'antigravity-sync') {
    console.log(JSON.stringify({enabled:true,cliInstalled:true,cliVersion:'1.5.22',versionSupported:true,
      authStatus:'signed_out',matched:false,lastSuccessAt:1,lastAttemptAt:1,nextSyncAt:601}))
  } else if (command === 'status') {
    if (fs.existsSync(${JSON.stringify(timeoutFlag)})) setInterval(() => {}, 1000)
    else console.log(JSON.stringify({connected:true,state:'idle',antigravity:{lastError:'连接 socks5://private:secret@proxy 失败'}}))
  }
}
`
  await writeFile(source, fixture, { mode: 0o755 })
  const listCalls = async (): Promise<string[][]> => (await readFile(calls, 'utf8')).trim().split('\n').map(line => JSON.parse(line))
  const inspection = await agent.synchronize()
  assert.equal(inspection.harnesses.codex.pathMismatch, false)
  assert.equal(inspection.harnesses.claude.pathMismatch, false)
  assert.deepEqual(await listCalls(), [
    ['inspect', '--json', '--binary', stable], ['install', 'codex', '--binary', stable, '--json'],
    ['install', 'claude', '--binary', stable, '--json'],
    ['inspect', '--json', '--binary', stable],
  ])
  assert.equal((await stat(stable)).mode & 0o777, 0o755)
  const initial = await stat(stable)
  await agent.synchronize()
  assert.equal((await stat(stable)).ino, initial.ino)
  assert.equal((await listCalls()).length, 5)
  const secret = 'local-token-fixture'
  assert.equal((await agent.testConnection({ relayUrl: 'https://relay.test', token: secret })).ok, false)
  assert.equal((await agent.saveConfig({ token: secret, deviceName: '测试机' })).hasToken, true)
  const agyProxyUrl = 'https://proxy-fixture:p%40ss-fixture@proxy.test:8080'
  await assert.rejects(agent.saveConfig({ deviceName: '失败', token: secret, agyProxyUrl }), (e: Error) => {
    assert.match(e.message, /写入失败/)
    assert.doesNotMatch(e.message, /local-token-fixture|proxy-fixture|ss-fixture|proxy\.test/)
    return true
  })
  const timeout = t.mock.method(globalThis, 'setTimeout')
  const usage = await agent.syncAntigravityUsage()
  assert.equal(usage.authStatus, 'signed_out')
  assert.equal(usage.accountEmail, '')
  assert.equal(usage.lastError, '')
  assert.deepEqual((await listCalls()).at(-1), ['antigravity-sync', '--json'])
  assert.equal((await agent.getStatus()).antigravity?.lastError, '连接 socks5://***@proxy 失败')
  await agent.inspect()
  assert.deepEqual(timeout.mock.calls.map(call => call.arguments[1]), [26000, 3500, 12000])
  timeout.mock.restore()
  await agent.installHarness('codex', { enableCodexFeature: true })
  await agent.uninstallHarness('claude')
  await agent.uninstallHarness('--all')
  const argumentsUsed = await listCalls()
  assert.deepEqual(argumentsUsed.slice(-4), [
    ['inspect', '--json', '--binary', stable],
    ['install', 'codex', '--binary', stable, '--enable-codex-feature', '--json'],
    ['uninstall', 'claude', '--json'],
    ['uninstall', '--all', '--json'],
  ])
  assert.doesNotMatch(JSON.stringify(argumentsUsed), /local-token-fixture|proxy-fixture|ss-fixture/)
  await agent.resume()
  assert.equal((await agent.waitReady()).connected, true)
  await writeFile(source, fixture + '\n')
  await agent.synchronize()
  assert.notEqual((await stat(stable)).ino, initial.ino)
  assert.equal(await readFile(stable, 'utf8'), fixture + '\n')
  assert.equal(agent.managing, true)
  await agent.pause()
  await writeFile(crashing, '')
  await agent.resume()
  const deadline = Date.now() + 6500
  while (!logs.format().includes('2 秒后重启') && Date.now() < deadline) await delay(50)
  assert.match(logs.format(), /1 秒后重启/)
  assert.match(logs.format(), /2 秒后重启/)
  await agent.pause()
  const afterPause = (await listCalls()).length
  await delay(2150)
  assert.equal((await listCalls()).length, afterPause)
  assert.doesNotMatch(logs.format(), /private-stream-fixture|private-error-fixture/)
  assert.equal(agent.managing, false)
  await writeFile(timeoutFlag, '')
  await assert.rejects(agent.getStatus(), /代理命令执行超时/)
})
