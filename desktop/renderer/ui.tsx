import { useEffect, useRef } from 'react'
import type { ButtonHTMLAttributes, ReactNode } from 'react'

const paths = {
  back: 'm14 6-6 6 6 6', arrow: 'M4 12h15m-6-6 6 6-6 6',
  hide: 'M5 12h14', close: 'm6 6 12 12M18 6 6 18', check: 'm4 12 5 5L20 6',
  down: 'm6 9 6 6 6-6', pause: 'M8 5v14M16 5v14', play: 'm8 5 10 7-10 7z',
  eye: 'M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12Zm13 0a3 3 0 1 1-6 0 3 3 0 0 1 6 0Z',
  eyeOff: 'm3 3 18 18M10 5.2c6.6-1.4 12 6.8 12 6.8a21 21 0 0 1-3.5 4M6.3 6.4A21 21 0 0 0 2 12s3.5 7 10 7a10 10 0 0 0 4-1',
  settings: 'm9.5 3-.5 2.6-2 .9-2.3-.8-2 3.5 1.9 1.7v2.2l-1.9 1.7 2 3.5 2.4-.8 1.9.9.5 2.6h5l.5-2.6 1.9-.9 2.4.8 2-3.5-1.9-1.7v-2.2l1.9-1.7-2-3.5-2.4.8-1.9-.9-.5-2.6Zm5.5 9a3 3 0 1 1-6 0 3 3 0 0 1 6 0Z',
  refresh: 'M20 10a8 8 0 1 0-.6 6M20 4v6h-6', exit: 'M10 4H5v16h5m4-13 5 5-5 5m-5-5h10',
  log: 'M5 3h10l4 4v14H5zM8 11h8m-8 4h6', copy: 'M8 8h12v13H8zM16 4V2H3v14h2',
  folder: 'M3 6h6l2 2h10v12H3z', device: 'M3 4h18v12H3zM9 20h6m-3-4v4',
  link: 'm9 15 6-6m-5-1 2-2a4.3 4.3 0 0 1 6 6l-2 2m-2 2-2 2a4.3 4.3 0 0 1-6-6l2-2',
  key: 'M14 4a6 6 0 0 0-6 7L3 16v5h5v-3h3l3-3a5.5 5.5 0 1 0 0-11Zm2.5 3.5h.1',
  pulse: 'M2 13h5l3-8 4 14 3-8 2 2h3',
  codex: 'm7 8 4 4-4 4m6 0h5', antigravity: 'm3 17 8-12h2l8 12M6 15c3 0 5-1 6-4 1 3 3 4 6 4',
  dsh: 'M3 9c3 0 4 2 5 3 3 3 7 3 10-1l3-3-1 6c-3 5-7 6-12 3-3-2-4-5-5-8Zm12 1 2-4 2 3',
  zcode: 'M5 6h13L6 18h13', alert: 'M12 5v8m0 4h.01', file: 'M6 3h8l4 4v14H6zM14 3v5h4',
}
export type IconName = keyof typeof paths
export function Icon({ name, size = 16 }: { name: IconName; size?: number }) {
  return <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor"
    strokeWidth="1.65" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={paths[name]} /></svg>
}
export function IconButton({ icon, label, ...props }: ButtonHTMLAttributes<HTMLButtonElement> & { icon: IconName; label: string }) {
  return <button type="button" className="icon-button" title={label} aria-label={label} {...props}><Icon name={icon} /></button>
}
export function Switch({ checked, label, disabled, onClick }: {
  checked: boolean; label: string; disabled?: boolean; onClick: () => void
}) {
  return <button type="button" role="switch" title={label} aria-label={label} aria-checked={checked}
    disabled={disabled} onClick={onClick} className="switch"><span /></button>
}
export function Brand() {
  return <div className="brand"><span className="brand-lights" aria-hidden="true"><i /><i /><i /></span>Vibe Light</div>
}
export function Sheet({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const dialog = ref.current!
    dialog.showModal()
    return () => { if (dialog.open) dialog.close() }
  }, [])
  return <dialog ref={ref} className="sheet" aria-label={title} onCancel={e => { e.preventDefault(); onClose() }}
    onClick={e => {
      const rect = e.currentTarget.getBoundingClientRect()
      if (e.target === e.currentTarget && (e.clientY < rect.top || e.clientX < rect.left || e.clientX > rect.right)) onClose()
    }}>
    <div className="sheet-heading"><h2>{title}</h2><IconButton icon="close" label="关闭" onClick={onClose} /></div>
    {children}
  </dialog>
}
export type RunAction = (action: () => Promise<void>, success?: string) => Promise<void>
