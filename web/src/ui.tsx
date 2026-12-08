import { useEffect, useRef } from 'react'
import type { CSSProperties, ReactNode } from 'react'

const paths = {
  overview: 'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z',
  accounts: 'M4 6h16v12H4zM4 10h16M8 14h3',
  settings: 'M5 5v14m7-14v14m7-14v14M3 9h4m3 6h4m3-6h4',
  refresh: 'M20 11a8 8 0 0 0-14-5L4 8m0-5v5h5m-5 5a8 8 0 0 0 14 5l2-2m0 5v-5h-5',
  logout: 'M10 5H4v14h6m-1-7h12m-4-4 4 4-4 4',
  plus: 'M12 5v14M5 12h14',
  chevron: 'm6 9 6 6 6-6',
  up: 'm7 14 5-5 5 5',
  down: 'm7 10 5 5 5-5',
  edit: 'm5 16-1 4 4-1L20 7l-3-3zM14 7l3 3',
  key: 'M15 3a5 5 0 1 1-3 9L5 19H3v-3l7-7a5 5 0 0 1 5-6z',
  trash: 'M4 7h16m-14 0 1 13h10l1-13M9 7V4h6v3',
  copy: 'M8 8h12v12H8zM16 4H4v12',
  arrow: 'M11 5h8v8M19 5 8 16m9-2v5H5V7h5',
  close: 'm6 6 12 12M18 6 6 18',
  monitor: 'M3 4h18v12H3zM8 20h8m-4-4v4',
  pulse: 'M2 12h5l3-6 4 12 3-6h5',
  shield: 'M12 3 4 6v5c0 5 3 8 8 10 5-2 8-5 8-10V6zM9 12l2 2 4-4',
  link: 'M9 15l6-6m-6 9-2 2a3.5 3.5 0 0 1-5-5l4-4a3.5 3.5 0 0 1 5 0m2 2a3.5 3.5 0 0 0 5 0l4-4a3.5 3.5 0 0 0-5-5l-2 2',
} as const

export type IconName = keyof typeof paths

export function Icon({ name, spin = false }: { name: IconName; spin?: boolean }) {
  return <svg className={spin ? 'icon spin' : 'icon'} viewBox="0 0 24 24" fill="none" stroke="currentColor"
    strokeWidth="1.65" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={paths[name]} /></svg>
}

export function Brand() {
  return <span className="brand"><img src="/icon.svg" width="36" height="36" alt="" /><span>Home Hub</span></span>
}

export function ErrorNote({ message }: { message?: string }) {
  return message ? <p className="notice notice-error" role="alert">{message}</p> : null
}

export function EmptyState({ icon, title, children }: { icon: IconName; title: string; children?: ReactNode }) {
  return <div className="empty-state"><span className="empty-icon"><Icon name={icon} /></span><strong>{title}</strong>{children}</div>
}

export function PanelTitle({ icon, children, aside }: { icon: IconName; children: ReactNode; aside?: ReactNode }) {
  return <div className="section-heading"><h2><Icon name={icon} />{children}</h2>{aside}</div>
}

export function ColorMark({ color }: { color?: string }) {
  return <span className="color-mark" style={{ '--provider-color': color } as CSSProperties} aria-hidden="true" />
}

export function Modal({ title, onClose, children, locked = false }: {
  title: string; onClose: () => void; children: ReactNode; locked?: boolean
}) {
  const dialog = useRef<HTMLDialogElement>(null)

  useEffect(() => {
    const element = dialog.current
    element?.showModal()
    return () => element?.close()
  }, [])

  return <dialog ref={dialog} className="modal" aria-label={title} onCancel={(event) => {
    event.preventDefault()
    if (!locked) onClose()
  }}>
    <div className="modal-inner">
      <header className="modal-title">
        <h2>{title}</h2>
        <button type="button" className="button icon-button ghost" aria-label="关闭" onClick={onClose} disabled={locked}><Icon name="close" /></button>
      </header>
      {children}
    </div>
  </dialog>
}

export async function writeClipboard(value: string) {
  if (navigator.clipboard && window.isSecureContext) {
    await navigator.clipboard.writeText(value)
    return
  }
  const source = document.createElement('textarea')
  source.value = value
  source.className = 'clipboard-source'
  const focus = document.activeElement
  const container = document.querySelector('dialog[open]') ?? document.body
  container.append(source)
  source.select()
  try {
    if (!document.execCommand('copy')) throw new Error('复制失败')
  } finally {
    source.remove()
    if (focus instanceof HTMLElement) focus.focus()
  }
}
