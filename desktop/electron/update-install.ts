import { execFile, spawn } from 'node:child_process'
import { randomUUID } from 'node:crypto'
import { once } from 'node:events'
import { constants } from 'node:fs'
import { access, chmod, copyFile, lstat, mkdtemp, readdir, realpath, rm } from 'node:fs/promises'
import { basename, dirname, isAbsolute, join, win32 } from 'node:path'
import { promisify } from 'node:util'
import { redactLog } from '../shared/helpers.ts'
import { UpdateError } from '../shared/update.ts'

type Launch = (command: string, args: string[], env: NodeJS.ProcessEnv,
  options?: { cwd?: string; windowsHide?: boolean }) => Promise<void>
export interface InstallEnvironment {
  platform: NodeJS.Platform
  execPath: string
  env: NodeJS.ProcessEnv
  packaged: boolean
  launch?: Launch
  execute?: (command: string, args: string[]) => Promise<void>
  openPath?: (path: string) => Promise<string>
  log?: (message: string) => void
}

export function updateErrorDetail(error: unknown) {
  const { code, message, path } = (error ?? {}) as NodeJS.ErrnoException
  const detail = [code, typeof error === 'string' ? error : message]
    .filter(value => typeof value === 'string' || typeof value === 'number').join(' ')
  // 只取首行，避免记录命令输出、文件路径和带签名的下载地址。
  return redactLog(detail.split(/[\r\n]/, 1)[0], path).replace(/https?:\/\/\S+/gi, '[已脱敏]').slice(0, 512)
}

async function writable(path: string) {
  try { await access(path, constants.W_OK); return true } catch { return false }
}

async function macBundle(execPath: string) {
  const macOS = dirname(execPath), contents = dirname(macOS), app = dirname(contents)
  if (!isAbsolute(app) || basename(macOS) !== 'MacOS' || basename(contents) !== 'Contents' || !app.endsWith('.app')) return
  const target = await realpath(app).catch(() => '')
  if (!target.endsWith('.app') || app.startsWith('/Volumes/') || target.startsWith('/Volumes/') ||
    target.includes('/AppTranslocation/')) return
  if (await writable(dirname(target))) return target
}

export async function installPlan(runtime: InstallEnvironment, file: string) {
  const { platform, env, packaged } = runtime
  const auto = (target: string) => ({ installAction: 'auto' as const, manualHint: '', target })
  const manual = (manualHint: string) => ({ installAction: 'manual' as const, manualHint, target: '' })
  if (platform === 'darwin') {
    const target = packaged && await macBundle(runtime.execPath)
    return target ? auto(target) : manual('请解压安装包，将 Vibe Light.app 拖到「应用程序」中替换旧版。')
  }
  if (platform === 'win32') {
    return file.endsWith('.exe') ? auto(file) : manual('请退出 Vibe Light，解压后覆盖当前便携版目录。')
  }
  if (file.endsWith('.deb')) {
    return manual('sudo apt install "' + file.replace(/["$`\\]/g, '\\$&') + '"')
  }
  const image = env.APPIMAGE
  if (packaged && image && isAbsolute(image) && await writable(image) && await writable(dirname(image)) &&
    (await lstat(image)).isFile()) return auto(image)
  return manual('请退出 Vibe Light，用下载的 AppImage 替换旧版并允许执行。')
}

const detached: Launch = async (command, args, env, { cwd, windowsHide = true } = {}) => {
  const child = spawn(command, args, { detached: true, stdio: 'ignore', cwd, windowsHide, env })
  await once(child, 'spawn')
  child.unref()
}

// 脚本直接交给 sh，不落盘。进程号及所有路径均由位置参数传入。
const waitForExit = 'while kill -0 "$1" 2>/dev/null; do /bin/sleep 1; done\n'
const replaceBundle = waitForExit + `
if /bin/mv "$2" "$4"; then
  if /bin/mv "$3" "$2"; then
    /bin/rm -rf "$4"
  else
    /bin/mv "$4" "$2" || exit 1
  fi
fi
/bin/rm -rf "$5"
exec /usr/bin/open -n "$2"`
const replaceImage = waitForExit + `
if ! /bin/mv -f "$3" "$2"; then
  /bin/rm -f "$3"
fi
exec "$2"`

async function prepareMac(runtime: InstallEnvironment, zip: string, target: string, launch: Launch) {
  // 与原应用放在同一文件系统上，替换和回滚均可直接重命名。
  const directory = await mkdtemp(join(dirname(target), '.vibe-light-'))
  const execute = runtime.execute ?? promisify(execFile)
  try {
    await execute('/usr/bin/ditto', ['-xk', zip, directory])
    const entries = (await readdir(directory, { withFileTypes: true })).filter(item => item.isDirectory() && item.name.endsWith('.app'))
    const name = entries.find(item => item.name === 'Vibe Light.app')?.name ?? (entries.length === 1 ? entries[0].name : '')
    if (!name) throw new UpdateError('安装包中未找到 Vibe Light.app。')
    const bundle = join(directory, name)
    await access(join(bundle, 'Contents', 'Info.plist'))
    await access(join(bundle, 'Contents', 'MacOS', basename(runtime.execPath)), constants.X_OK)
    await execute('/usr/bin/xattr', ['-cr', bundle])
    await execute('/usr/bin/codesign', ['--force', '--deep', '--sign', '-', bundle])
    await launch('/bin/sh', ['-c', replaceBundle, 'vibe-update', String(process.pid), target, bundle,
      target + '.backup-' + randomUUID(), directory], runtime.env)
  } catch (error) {
    await rm(directory, { recursive: true, force: true })
    throw error
  }
}

export async function prepareInstall(runtime: InstallEnvironment, file: string, target: string) {
  const launch = runtime.launch ?? detached
  if (runtime.platform === 'darwin') return prepareMac(runtime, file, target, launch)
  if (runtime.platform === 'win32') {
    runtime.log?.('正在启动 Windows 静默更新安装包 ' + win32.basename(file) + '。')
    try {
      // 让 NSIS 等待旧版退出并在静默安装后重启，工作目录避开旧版安装目录。
      await launch(file, ['--updated', '/S', '--force-run'], runtime.env, { cwd: win32.dirname(file), windowsHide: false })
    } catch (error) {
      runtime.log?.('直接启动安装程序失败。' + (updateErrorDetail(error) || '原因未知。'))
      if (!runtime.openPath) throw error
      const reason = await runtime.openPath(file)
      if (reason !== '') throw new UpdateError('无法通过系统打开安装程序。' + updateErrorDetail(reason))
      runtime.log?.('回退成功，系统已打开安装向导。')
    }
    return
  }
  const temporary = target + '.update-' + randomUUID()
  try {
    await copyFile(file, temporary, constants.COPYFILE_EXCL)
    await chmod(temporary, 0o755)
    await launch('/bin/sh', ['-c', replaceImage, 'vibe-update', String(process.pid), target, temporary], runtime.env)
  } catch (error) {
    await rm(temporary, { force: true })
    throw error
  }
}
