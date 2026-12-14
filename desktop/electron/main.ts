import { app, BrowserWindow, clipboard, dialog, ipcMain, Menu, nativeTheme, shell } from 'electron'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { pathToFileURL } from 'node:url'
import { Controller, errorText } from './controller.ts'
import { getAutostart, setAutostart } from './autostart.ts'
import { PanelTray } from './tray.ts'
import type { DesktopActions, Reply } from '../shared/types.ts'

app.setName('Vibe Light')
app.commandLine.appendSwitch('lang', 'zh-CN')
let panel: BrowserWindow | undefined
let tray: PanelTray | undefined
let controller: Controller | undefined
let quitting = false
let cleaned = false
let pendingFocus = false
let rendererReady = false

function quit() { app.quit() }
function showPanel() {
  if (tray && rendererReady) tray.show()
  else pendingFocus = true
}
function toggleValue(value: boolean) {
  if (typeof value !== 'boolean') throw new Error('开关状态无效。')
  return value
}

function bindActions(win: BrowserWindow, runtime: Controller, url: string) {
  const actions: DesktopActions = {
    snapshot: async () => runtime.state,
    configure: input => runtime.configure(input),
    setPaused: paused => runtime.setPaused(toggleValue(paused)),
    setAutostart: enabled => runtime.setAutostart(toggleValue(enabled)),
    setHarness: (harness, enabled) => runtime.setHarness(harness, toggleValue(enabled)),
    pickZcodeFile: async () => {
      const result = await dialog.showOpenDialog(win, { title: '选择 ZCode 配置文件', buttonLabel: '选择文件',
        properties: ['openFile'], filters: [{ name: 'JSON 配置文件', extensions: ['json'] }] })
      return result.canceled ? null : result.filePaths[0] ?? null
    },
    useZcodeFile: file => runtime.useZcodeFile(file),
    setZcodeEvent: (event, checked) => runtime.setZcodeEvent(event, toggleValue(checked)),
    copyCommand: async event => { clipboard.writeText(runtime.command(event)) },
    checkUpdate: () => runtime.checkUpdate(),
    downloadUpdate: () => runtime.downloadUpdate(),
    installUpdate: () => runtime.installUpdate(),
    saveUpdateSettings: input => runtime.saveUpdateSettings(input),
    openReleasePage: () => runtime.openReleasePage(),
    revealUpdateFile: () => runtime.revealUpdateFile(),
    copyUpdateCommand: async () => { clipboard.writeText(await runtime.updater.updateCommand()) },
    logs: async () => runtime.logs.list(),
    copyLogs: async () => { clipboard.writeText(runtime.logs.format()) },
    clearLogs: async () => { runtime.logs.clear() },
    refresh: () => runtime.refresh(),
    hide: async () => { win.hide() },
    quit: async () => { setImmediate(quit) },
  }
  function register<K extends keyof DesktopActions>(key: K, action: DesktopActions[K]) {
    ipcMain.handle('vibe:' + key, async (event, ...args: Parameters<DesktopActions[K]>): Promise<Reply<unknown>> => {
      const frame = event.senderFrame
      if (event.sender !== win.webContents || !frame || frame !== win.webContents.mainFrame || frame.url !== url) {
        return { ok: false, error: '请求来源无效。' }
      }
      try {
        const invoke = action as (...params: Parameters<DesktopActions[K]>) => Promise<unknown>
        return { ok: true, value: await invoke(...args) }
      } catch (error) { return { ok: false, error: errorText(error) } }
    })
  }
  for (const key of Object.keys(actions) as (keyof DesktopActions)[]) register(key, actions[key])
}

async function start() {
  if (process.platform === 'darwin') app.dock?.hide()
  if (process.platform === 'win32') app.setAppUserModelId('site.eggleader.vibe-light')
  nativeTheme.themeSource = 'dark'
  const appPath = app.getAppPath()
  const iconDir = join(appPath, 'resources', 'icons')
  // 运行时读取打包后的元数据，避免构建时把默认仓库和标签内联进主进程。
  const { vibeUpdateRepo, vibeReleaseTag } = JSON.parse(readFileSync(join(appPath, 'package.json'), 'utf8'))
  const runtime = new Controller({ appPath, resourcesPath: process.resourcesPath, packaged: app.isPackaged,
    userData: app.getPath('userData'), version: app.getVersion(), vibeUpdateRepo, vibeReleaseTag },
  { read: getAutostart, write: setAutostart }, {
    openExternal: url => shell.openExternal(url), reveal: path => shell.showItemInFolder(path), quit: () => setImmediate(quit),
  })
  controller = runtime
  const win = new BrowserWindow({ width: 410, height: 640, show: false, frame: false, resizable: false,
    maximizable: false, fullscreenable: false, skipTaskbar: true, backgroundColor: '#17191b',
    title: 'Vibe Light', icon: join(iconDir, 'icon.png'), autoHideMenuBar: true,
    webPreferences: { preload: join(__dirname, 'preload.cjs'), contextIsolation: true, nodeIntegration: false, sandbox: true },
  })
  panel = win
  win.webContents.setWindowOpenHandler(() => ({ action: 'deny' }))
  win.webContents.on('will-navigate', event => event.preventDefault())
  win.webContents.session.setPermissionRequestHandler((_contents, _permission, callback) => callback(false))
  win.on('close', event => { if (!quitting) { event.preventDefault(); win.hide() } })
  const file = join(appPath, 'dist', 'renderer', 'index.html')
  const dev = !app.isPackaged && process.env.VIBE_RENDERER_URL
  const devUrl = dev && /^http:\/\/127\.0\.0\.1:\d+\/?$/.test(dev) ? new URL(dev).href : ''
  bindActions(win, runtime, devUrl || pathToFileURL(file).href)
  tray = new PanelTray(iconDir, win, paused => {
    void runtime.setPaused(paused).catch(error => { runtime.state.error = errorText(error); runtime.onChange(); showPanel() })
  }, quit)
  runtime.onChange = () => {
    if (win.isDestroyed() || quitting) return
    tray?.update(runtime.state)
    win.webContents.send('vibe:state', runtime.state)
  }
  let logUpdate: NodeJS.Immediate | undefined
  runtime.logs.onChange = () => {
    if (logUpdate || quitting) return
    logUpdate = setImmediate(() => {
      logUpdate = undefined
      if (!win.isDestroyed() && !quitting) win.webContents.send('vibe:logs-changed', runtime.logs.list())
    })
  }
  win.on('show', () => tray?.update(runtime.state))
  win.on('hide', () => tray?.update(runtime.state))
  tray.update(runtime.state)
  await runtime.initialize()
  if (quitting) return
  if (devUrl) await win.loadURL(devUrl)
  else await win.loadFile(file)
  rendererReady = true
  const hidden = process.argv.includes('--hidden') || (process.platform === 'darwin' && app.getLoginItemSettings().wasOpenedAtLogin)
  if (pendingFocus || !hidden || !runtime.configured) showPanel()
}

if (!app.requestSingleInstanceLock()) {
  app.quit()
} else {
  app.on('second-instance', showPanel)
  app.on('activate', () => { if (rendererReady) showPanel() })
  app.on('window-all-closed', () => { /* 关闭面板后由托盘继续托管代理。 */ })
  app.on('before-quit', event => {
    if (cleaned) return
    event.preventDefault()
    if (quitting) return
    quitting = true
    void (async () => {
      try { await controller?.dispose() } catch (error) {
        controller?.logs.add('应用', errorText(error))
      } finally {
        tray?.destroy()
        cleaned = true
        app.quit()
      }
    })()
  })
  process.once('SIGTERM', quit)
  process.once('SIGINT', quit)
  void app.whenReady().then(async () => {
    Menu.setApplicationMenu(process.platform === 'darwin' ? Menu.buildFromTemplate([
      { label: 'Vibe Light', submenu: [{ label: '隐藏面板', accelerator: 'Cmd+W', click: () => panel?.hide() },
        { label: '退出 Vibe Light', accelerator: 'Cmd+Q', click: quit }] },
      { label: '编辑', submenu: [{ role: 'undo', label: '撤销' }, { role: 'redo', label: '重做' }, { type: 'separator' },
        { role: 'cut', label: '剪切' }, { role: 'copy', label: '复制' }, { role: 'paste', label: '粘贴' },
        { role: 'selectAll', label: '全选' }] },
    ]) : null)
    await start()
  }).catch(error => { dialog.showErrorBox('Vibe Light 启动失败', errorText(error)); quit() })
}
