import { spawnSync } from 'node:child_process'
import { chmodSync, existsSync, mkdirSync, renameSync, rmSync, statSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('../', import.meta.url))
const [target, arch] = process.argv.slice(2)
const goos = { mac: 'darwin', win: 'windows', linux: 'linux' }[target]
const goarch = { x64: 'amd64', arm64: 'arm64' }[arch]
if (!goos || !goarch) throw new Error('请指定目标系统和架构，如 mac arm64。')
const dest = join(root, 'resources', 'bin', target + '-' + arch, target === 'win' ? 'vibe-agent.exe' : 'vibe-agent')
if (existsSync(dest) && statSync(dest).isFile() && statSync(dest).size > 0) {
  if (target !== 'win') chmodSync(dest, 0o755)
  console.info('使用已准备的代理：', dest)
} else {
  mkdirSync(dirname(dest), { recursive: true })
  const temporary = dest + '.tmp.' + process.pid
  try {
    const result = spawnSync('go', ['build', '-mod=readonly', '-trimpath', '-ldflags',
      '-s -w -X main.version=' + (process.env.npm_package_version || 'dev'), '-o', temporary, './cmd/vibe-agent'], {
      cwd: join(root, '..', 'agent'), stdio: 'inherit', windowsHide: true,
      env: { ...process.env, CGO_ENABLED: '0', GOOS: goos, GOARCH: goarch, GOWORK: 'off' },
    })
    if (result.error || result.status !== 0) throw new Error('编译代理失败。可预先将目标二进制放入 ' + dest, { cause: result.error })
    if (target !== 'win') chmodSync(temporary, 0o755)
    renameSync(temporary, dest)
  } finally {
    rmSync(temporary, { force: true })
  }
}
