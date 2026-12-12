import { Menu, Tray, nativeImage, screen } from 'electron'
import type { BrowserWindow, NativeImage } from 'electron'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { panelBounds, trayKey } from '../shared/helpers.ts'
import type { Rect } from '../shared/helpers.ts'
import type { DesktopSnapshot, TrayKey } from '../shared/types.ts'

const stateTitles = { yellow: '等待输入', red: '正在运行', green: '空闲', gray: '未连接' }
export class PanelTray {
  private tray: Tray
  private window: BrowserWindow
  private menu?: Menu
  private images = new Map<TrayKey, NativeImage>()
  private key: TrayKey = 'gray'
  private signature = ''
  private pause: (paused: boolean) => void
  private quit: () => void

  constructor(iconDir: string, window: BrowserWindow, pause: (paused: boolean) => void, quit: () => void) {
    this.window = window
    this.pause = pause
    this.quit = quit
    for (const key of ['gray', 'red', 'yellow', 'green'] as const) {
      const name = join(iconDir, 'tray-' + key)
      const image = nativeImage.createFromPath(name + '.png')
      if (!image.getScaleFactors().includes(2)) {
        image.addRepresentation({ scaleFactor: 2, buffer: readFileSync(name + '@2x.png') })
      }
      this.images.set(key, image)
    }
    this.tray = new Tray(this.images.get('gray')!)
    this.tray.setToolTip('Vibe Light')
    this.tray.on('click', (_event, bounds) => this.toggle(bounds))
    if (process.platform !== 'linux') this.tray.on('right-click', () => this.tray.popUpContextMenu(this.menu))
  }

  show(clickBounds?: Rect) {
    // 部分 Linux 指示器不公开图标坐标，点击时的指针仍位于相应显示器上。
    const bounds = clickBounds?.width ? clickBounds : process.platform === 'linux' ? undefined : this.tray.getBounds()
    const anchor = bounds?.width && bounds.height ? bounds : { ...screen.getCursorScreenPoint(), width: 1, height: 1 }
    const area = screen.getDisplayMatching(anchor).workArea
    if (this.window.isMinimized()) this.window.restore()
    this.window.setBounds(panelBounds(anchor, area))
    this.window.show()
    this.window.focus()
  }
  toggle(bounds?: Rect) {
    if (this.window.isVisible() && !this.window.isMinimized()) this.window.hide()
    else this.show(bounds)
  }
  update(state: DesktopSnapshot) {
    const paused = state.prefs.paused
    const status = state.status
    const key = trayKey(paused, Boolean(status?.connected), status?.state)
    if (this.key !== key) {
      this.tray.setImage(this.images.get(key)!)
      this.key = key
    }
    const summary = paused ? '已暂停上报' : stateTitles[key]
    const detail = paused ? '' : status?.connected
      ? ' · ' + status.lastLatencyMs + 'ms'
      : state.statusError || state.error || ''
    const tooltip = 'Vibe Light · ' + summary + (detail && !detail.startsWith(' · ') ? '\n' : '') + detail
    const visible = this.window.isVisible()
    const canPause = Boolean(state.inspection?.hasToken && state.inspection.relayUrl && !state.busy)
    const signature = JSON.stringify([tooltip, visible, canPause, paused])
    if (signature === this.signature) return
    this.signature = signature
    this.tray.setToolTip(tooltip)
    this.menu = Menu.buildFromTemplate([
      { label: summary + (status?.connected && !paused ? ' · ' + status.lastLatencyMs + 'ms' : ''), enabled: false },
      { type: 'separator' },
      { label: visible ? '隐藏主面板' : '打开主面板', click: () => this.toggle() },
      { label: paused ? '恢复上报' : '暂停上报', enabled: canPause, click: () => this.pause(!paused) },
      { type: 'separator' },
      { label: '退出 Vibe Light', click: this.quit },
    ])
    // Linux 指示器通过已注册的菜单工作，其他平台保留独立的左键切换。
    if (process.platform === 'linux') this.tray.setContextMenu(this.menu)
  }
  destroy() { this.tray.destroy() }
}
