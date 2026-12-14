import { contextBridge, ipcRenderer } from 'electron'
import type { DesktopAPI, DesktopActions, DesktopSnapshot, LogEntry, Reply } from '../shared/types.ts'

async function call<K extends keyof DesktopActions>(
  name: K, ...args: Parameters<DesktopActions[K]>
): Promise<Awaited<ReturnType<DesktopActions[K]>>> {
  const result: Reply<Awaited<ReturnType<DesktopActions[K]>>> = await ipcRenderer.invoke('vibe:' + name, ...args)
  if (!result.ok) throw new Error(result.error)
  return result.value
}
function subscribe<T>(channel: string, callback: (data: T) => void) {
  const handler = (_event: Electron.IpcRendererEvent, data: T) => callback(data)
  ipcRenderer.on(channel, handler)
  return () => { ipcRenderer.removeListener(channel, handler) }
}

const api: DesktopAPI = {
  snapshot: () => call('snapshot'),
  configure: input => call('configure', input),
  setPaused: paused => call('setPaused', paused),
  setAutostart: enabled => call('setAutostart', enabled),
  setHarness: (harness, enabled) => call('setHarness', harness, enabled),
  pickZcodeFile: () => call('pickZcodeFile'),
  useZcodeFile: path => call('useZcodeFile', path),
  setZcodeEvent: (event, checked) => call('setZcodeEvent', event, checked),
  copyCommand: event => call('copyCommand', event),
  checkUpdate: () => call('checkUpdate'),
  downloadUpdate: () => call('downloadUpdate'),
  installUpdate: () => call('installUpdate'),
  saveUpdateSettings: input => call('saveUpdateSettings', input),
  openReleasePage: () => call('openReleasePage'),
  revealUpdateFile: () => call('revealUpdateFile'),
  copyUpdateCommand: () => call('copyUpdateCommand'),
  logs: () => call('logs'),
  clearLogs: () => call('clearLogs'),
  copyLogs: () => call('copyLogs'),
  refresh: () => call('refresh'),
  hide: () => call('hide'),
  quit: () => call('quit'),
  onSnapshot: listener => subscribe<DesktopSnapshot>('vibe:state', listener),
  onLogs: listener => subscribe<LogEntry[]>('vibe:logs-changed', listener),
}
contextBridge.exposeInMainWorld('vibeDesktop', api)
