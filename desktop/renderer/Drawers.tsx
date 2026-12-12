import { useEffect, useRef, useState } from 'react'
import type { DesktopSnapshot, LogEntry } from '../shared/types.ts'
import { Icon, IconButton, Sheet } from './ui.tsx'
import type { RunAction } from './ui.tsx'

const eventNames: Record<string, string> = {
  SessionStart: '会话开始', UserPromptSubmit: '提交提示', PreToolUse: '工具调用前',
  PermissionRequest: '请求权限', PostToolUse: '工具调用后', PostToolUseFailure: '工具调用失败', Stop: '本轮结束',
}

export function ZcodeDrawer({ state, close }: { state: DesktopSnapshot; close: () => void }) {
  const [message, setMessage] = useState('')
  const [error, setError] = useState('')
  const hooks = state.inspection?.harnesses.zcode
  const api = window.vibeDesktop
  const run: RunAction = async (action, success = '') => {
    setError(''); setMessage('')
    try { await action(); setMessage(success) } catch (e) { setError((e as Error).message) }
  }
  return <Sheet title="配置 ZCode" onClose={close}><div className="sheet-body scroll">
    <p className="sheet-note">在 ZCode 的「设置 → Hooks」中，为每个事件粘贴对应命令，完成后勾选。</p>
    <div className="event-list">{hooks?.commands.map(entry => <div className="event-row" key={entry.event}>
      <label className="event-label"><input type="checkbox" checked={state.prefs.zcodeCheckedEvents.includes(entry.event)}
        aria-label={eventNames[entry.event] + '已配置'} disabled={state.busy}
        onChange={e => void run(() => api.setZcodeEvent(entry.event, e.target.checked))} />
        <span><strong>{eventNames[entry.event] || entry.event}</strong><code>{entry.event}</code></span></label>
      <IconButton icon="copy" label={'复制' + (eventNames[entry.event] || entry.event) + '命令'}
        onClick={() => void run(() => api.copyCommand(entry.event), '已复制' + (eventNames[entry.event] || entry.event) + '命令。')} />
      <code className="command-preview" title={entry.command}>{entry.command}</code>
    </div>)}</div>
    <h3>通过配置文件适配</h3>
    <div className="file-picker"><Icon name="file" /><code title={state.prefs.zcodeConfigPath}>{state.prefs.zcodeConfigPath || '尚未选择 JSON 文件'}</code>
      <button className="small-button" disabled={state.busy} onClick={() => void run(async () => {
        const path = await api.pickZcodeFile()
        if (path) await api.useZcodeFile(path)
      })}>选择文件</button></div>
    <div className="file-actions">
      <button className="small-button" disabled={state.busy || !state.prefs.zcodeConfigPath}
        onClick={() => void run(() => api.setHarness('zcode', true), '已写入 ZCode Hooks。')}>写入 Hooks</button>
      <button className="small-button" disabled={state.busy || !state.prefs.zcodeConfigPath || !hooks?.hooksInstalled}
        onClick={() => void run(() => api.setHarness('zcode', false), '已卸载托管 Hooks。')}>卸载 Hooks</button>
    </div>
  </div>{(message || error) && <div role={error ? 'alert' : 'status'} className={'sheet-message ' + (error ? 'warning' : '')}>{error || message}</div>}</Sheet>
}

export function LogsDrawer({ close }: { close: () => void }) {
  const [entries, setEntries] = useState<LogEntry[]>([])
  const [message, setMessage] = useState('')
  const list = useRef<HTMLDivElement>(null)
  const follow = useRef(true)
  useEffect(() => {
    let live = true, received = false
    const off = window.vibeDesktop.onLogs(lines => { received = true; setEntries(lines) })
    void window.vibeDesktop.logs().then(lines => { if (live && !received) setEntries(lines) })
      .catch(error => { if (live) setMessage((error as Error).message) })
    return () => { live = false; off() }
  }, [])
  useEffect(() => { if (follow.current && list.current) list.current.scrollTop = list.current.scrollHeight }, [entries])
  async function action(copy: boolean) {
    try {
      if (copy) await window.vibeDesktop.copyLogs()
      else await window.vibeDesktop.clearLogs()
      setMessage(copy ? '已复制脱敏日志。' : '日志已清空。')
    } catch (error) { setMessage((error as Error).message) }
  }
  return <Sheet title="运行日志" onClose={close}>
    <div className="log-toolbar"><span>最近 {entries.length} / 300 行</span><div>
      <button className="small-button" disabled={!entries.length} onClick={() => void action(true)}>复制日志</button>
      <button className="small-button" disabled={!entries.length} onClick={() => void action(false)}>清空</button></div></div>
    <div className="log-list scroll" ref={list} onScroll={e => {
      const node = e.currentTarget
      follow.current = node.scrollHeight - node.scrollTop - node.clientHeight < 32
    }}>{entries.length === 0 ? <p>暂无日志</p> : entries.map(line => <div className="log-line" key={line.id}>
      <time dateTime={line.at} title={line.at}>{new Date(line.at).toLocaleTimeString('zh-CN', { hour12: false })}</time>
      <span className={line.source === '代理错误' ? 'log-source stderr' : 'log-source'}>{line.source}</span>
      <div>{line.text}</div></div>)}</div>
    {message && <p className="sheet-message" role="status">{message}</p>}
  </Sheet>
}
