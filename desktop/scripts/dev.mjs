import { spawn, spawnSync } from 'node:child_process'
import { existsSync } from 'node:fs'
import { homedir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { createServer } from 'vite'
import electron from 'electron'

const root = fileURLToPath(new URL('../', import.meta.url))
const target = { darwin: 'mac', win32: 'win', linux: 'linux' }[process.platform]
const stable = process.platform === 'win32'
  ? join(process.env.LOCALAPPDATA || join(homedir(), 'AppData', 'Local'), 'VibeLight', 'bin', 'vibe-agent.exe')
  : join(homedir(), '.vibe-light', 'bin', 'vibe-agent')
if (!process.env.VIBE_AGENT_BIN && !existsSync(stable)) {
  const prep = spawnSync(process.execPath, ['scripts/prepare-agent.mjs', target, process.arch],
    { cwd: root, stdio: 'inherit', windowsHide: true })
  if (prep.status !== 0) throw new Error('开发代理尚未就绪，可用 VIBE_AGENT_BIN 指定本机二进制。')
}

const server = await createServer({ server: { host: '127.0.0.1', port: 5173 } })
await server.listen()
const address = server.httpServer.address()
const env = { ...process.env, VIBE_RENDERER_URL: 'http://127.0.0.1:' + address.port }
delete env.ELECTRON_RUN_AS_NODE
const child = spawn(electron, [root, ...process.argv.slice(2)], { cwd: root, env, stdio: 'inherit', windowsHide: true })
for (const signal of ['SIGINT', 'SIGTERM']) process.once(signal, () => child.kill('SIGTERM'))
try {
  process.exitCode = await new Promise((resolve, reject) => {
    child.once('error', reject)
    child.once('close', code => resolve(code ?? 0))
  })
} finally {
  await server.close()
}
