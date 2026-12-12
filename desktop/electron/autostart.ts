import { app } from 'electron'
import { mkdir, readFile, rename, rm, writeFile } from 'node:fs/promises'
import { homedir } from 'node:os'
import { dirname, join } from 'node:path'
import { linuxAutostartEntry } from '../shared/helpers.ts'

const desktopFile = () => join(homedir(), '.config', 'autostart', 'vibe-light.desktop')
const appArgs = () => app.isPackaged ? [] : [app.getAppPath()]

export async function getAutostart(): Promise<boolean> {
  if (process.platform !== 'linux') {
    return app.getLoginItemSettings({ path: process.execPath, args: [...appArgs(), '--hidden'] }).openAtLogin
  }
  try {
    const data = await readFile(desktopFile(), 'utf8')
    return /^Exec=.+/m.test(data) && !/^(Hidden=true|X-GNOME-Autostart-enabled=false)\s*$/im.test(data)
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === 'ENOENT') return false
    throw error
  }
}

export async function setAutostart(enabled: boolean) {
  if (process.platform !== 'linux') {
    // 旧版本识别 openAsHidden，新版本 macOS 在启动时通过 wasOpenedAtLogin 判断。
    const settings = { openAtLogin: enabled, openAsHidden: true, path: process.execPath, args: [...appArgs(), '--hidden'] }
    app.setLoginItemSettings(settings)
    return
  }
  const file = desktopFile()
  if (!enabled) { await rm(file, { force: true }); return }
  await mkdir(dirname(file), { recursive: true })
  const temporary = file + '.tmp.' + process.pid
  try {
    const image = process.env.APPIMAGE
    await writeFile(temporary, linuxAutostartEntry(image || process.execPath, image ? [] : appArgs()), { mode: 0o600 })
    await rename(temporary, file)
  } finally { await rm(temporary, { force: true }) }
}
