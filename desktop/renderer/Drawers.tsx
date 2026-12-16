import { useEffect, useRef, useState } from 'react'
import type { LogEntry } from '../shared/types.ts'
import { Sheet } from './ui.tsx'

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
