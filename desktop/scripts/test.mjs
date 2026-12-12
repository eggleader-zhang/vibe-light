import { mkdtemp, mkdir, readdir, rm } from 'node:fs/promises'
import { join } from 'node:path'
import { spawnSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('../', import.meta.url))
const entries = (await readdir(join(root, 'tests'))).filter(name => name.endsWith('.test.ts'))
let files = entries.map(name => join(root, 'tests', name))
let directory
try {
  // 新版 Node 可以直接运行类型可擦除的测试，离线时也能验证共享逻辑。
  if (!process.features.typescript) {
    const { build } = await import('esbuild')
    const work = join(root, '.work')
    await mkdir(work, { recursive: true })
    directory = await mkdtemp(join(work, 'tests-'))
    await build({ entryPoints: files, outdir: directory, bundle: true, format: 'cjs',
      platform: 'node', target: 'node20', outExtension: { '.js': '.cjs' } })
    files = entries.map(name => join(directory, name.replace(/\.ts$/, '.cjs')))
  }
  const test = spawnSync(process.execPath, ['--test', ...files], { cwd: root, stdio: 'inherit', windowsHide: true })
  if (test.error) throw test.error
  process.exitCode = test.status ?? 1
} finally {
  if (directory) await rm(directory, { recursive: true, force: true })
}
