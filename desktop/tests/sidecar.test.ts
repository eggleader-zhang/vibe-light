import assert from 'node:assert/strict'
import { mkdir, mkdtemp, readFile, rm, stat, writeFile } from 'node:fs/promises'
import { dirname, join } from 'node:path'
import { test } from 'node:test'
import { setTimeout as delay } from 'node:timers/promises'
import { Sidecar } from '../electron/sidecar.ts'
import { LogBuffer } from '../electron/logs.ts'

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
    console.log('{"ok":false,"error":"写入失败"}')
    console.error('token=' + data.token)
    process.exitCode = 1
  } else if (command === 'config-save') {
    console.log(JSON.stringify({ok:true,hasToken:!!data.token,deviceName:data.deviceName,dshSessionsDir:data.dshSessionsDir}))
  } else if (command === 'status') {
    if (fs.existsSync(${JSON.stringify(timeoutFlag)})) setInterval(() => {}, 1000)
    else console.log('{"connected":true,"state":"idle"}')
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
  await assert.rejects(agent.saveConfig({ deviceName: '失败', token: secret }), (e: Error) => e.message.includes('写入失败') && !e.message.includes(secret))
  await agent.inspect()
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
  assert.doesNotMatch(JSON.stringify(argumentsUsed), /local-token-fixture/)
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
