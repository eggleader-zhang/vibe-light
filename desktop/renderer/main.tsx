import { StrictMode, useEffect, useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import type { DesktopSnapshot } from '../shared/types.ts'
import { Settings } from './Settings.tsx'
import { Panel } from './Panel.tsx'
import { LogsDrawer, ZcodeDrawer } from './Drawers.tsx'
import { Brand, IconButton } from './ui.tsx'
import type { RunAction } from './ui.tsx'
import './style.css'

function App() {
  const [state, setState] = useState<DesktopSnapshot | null>(null)
  const [view, setView] = useState<'settings' | 'panel' | null>(null)
  const [sheet, setSheet] = useState<'logs' | 'zcode' | null>(null)
  const [notice, setNotice] = useState<{ text: string; error: boolean } | null>(null)
  const [bootError, setBootError] = useState('')
  const dismiss = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  useEffect(() => {
    let live = true
    const receive = (next: DesktopSnapshot) => {
      if (!live) return
      setState(previous => previous && previous.revision > next.revision ? previous : next)
      setView(previous => previous ?? (next.prefs.onboardingCompleted && next.inspection?.hasToken && next.inspection.relayUrl ? 'panel' : 'settings'))
    }
    const off = window.vibeDesktop.onSnapshot(receive)
    void window.vibeDesktop.snapshot().then(receive).catch(error => { if (live) setBootError((error as Error).message) })
    return () => { live = false; off(); clearTimeout(dismiss.current) }
  }, [])
  const run: RunAction = async (action, success) => {
    clearTimeout(dismiss.current)
    setNotice(null)
    try { await action(); if (success) setNotice({ text: success, error: false }) }
    catch (error) { setNotice({ text: (error as Error).message, error: true }) }
    dismiss.current = setTimeout(() => setNotice(null), 6000)
  }
  const secondary = view === 'settings' && state?.prefs.onboardingCompleted && state.inspection?.hasToken
  return <div className="app">
    <header className="titlebar">
      {secondary && <IconButton icon="back" label="返回主面板" disabled={state.busy} onClick={() => setView('panel')} />}
      <Brand />{state && <span className="version">v{state.version}</span>}
      <div className="titlebar-end"><IconButton icon="hide" label="隐藏到托盘" onClick={() => void run(() => window.vibeDesktop.hide())} /></div>
    </header>
    {!state ? <p className="loading" role="status">{bootError || '正在读取本机状态…'}</p>
      : view === 'settings' ? <Settings state={state} onDone={() => setView('panel')} run={run} />
      : <Panel state={state} run={run} settings={() => setView('settings')} openLogs={() => setSheet('logs')} openZcode={() => setSheet('zcode')} />}
    {notice && <div role={notice.error ? 'alert' : 'status'} className={'notice ' + (notice.error ? 'warning' : '')}>
      <span>{notice.text}</span><IconButton icon="close" label="关闭提示" onClick={() => setNotice(null)} /></div>}
    {sheet === 'logs' && <LogsDrawer close={() => setSheet(null)} />}
    {sheet === 'zcode' && state && <ZcodeDrawer state={state} close={() => setSheet(null)} />}
  </div>
}
createRoot(document.getElementById('root')!).render(<StrictMode><App /></StrictMode>)
