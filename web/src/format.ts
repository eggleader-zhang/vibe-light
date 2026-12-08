import type { DeviceState, Phase, QuotaStatus, QuotaWindow } from './api'

export type Tone = 'success' | 'warning' | 'danger' | 'neutral'

export const states: Record<QuotaStatus, { label: string; tone: Tone }> = {
  ok: { label: '正常', tone: 'success' },
  stale: { label: '缓存', tone: 'warning' },
  auth_required: { label: '需重新授权', tone: 'warning' },
  rate_limited: { label: '耗尽', tone: 'danger' },
  error: { label: '出错', tone: 'danger' },
}

export const deviceStates: Record<DeviceState, string> = {
  waiting_input: '待确认', running: '运行中', idle: '空闲', offline: '离线',
}

export const phaseLabels: Record<Phase, { label: string; tone: Tone }> = {
  waiting: { label: '等待刷新', tone: 'neutral' },
  querying: { label: '正在查询', tone: 'neutral' },
  transferring: { label: '正在同步', tone: 'neutral' },
  done: { label: '刷新完成', tone: 'success' },
  auth_required: { label: '需重新授权', tone: 'warning' },
  partial: { label: '部分失败', tone: 'warning' },
  failed: { label: '刷新失败', tone: 'danger' },
}

export function isTerminal(phase: Phase) {
  return phase === 'done' || phase === 'failed' || phase === 'partial' || phase === 'auth_required'
}

const dateTime = new Intl.DateTimeFormat('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false })
const time = new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })

export function dateLabel(epoch: number) {
  return epoch > 0 ? dateTime.format(epoch * 1000) : '暂无'
}

export function timeLabel(epoch: number) {
  return epoch > 0 ? time.format(epoch * 1000) : '暂无'
}

export function duration(seconds: number) {
  const value = Math.max(0, Math.floor(seconds))
  const days = Math.floor(value / 86400)
  const hours = Math.floor(value / 3600) % 24
  const minutes = Math.floor(value / 60) % 60
  if (days) return `${days} 天 ${hours} 小时`
  if (hours) return `${hours} 小时 ${minutes} 分钟`
  if (minutes) return `${minutes} 分 ${value % 60} 秒`
  return `${value} 秒`
}

export function percentage(window: QuotaWindow) {
  if (window.isUnlimited) return undefined
  let remaining = window.percentRemainingBp
  if (remaining === undefined && window.limit && window.limit > 0) {
    if (window.remaining !== undefined) remaining = window.remaining / window.limit * 10000
    else if (window.used !== undefined) remaining = (1 - window.used / window.limit) * 10000
  }
  return remaining === undefined ? undefined : Math.min(100, Math.max(0, remaining / 100))
}

export function quotaState(status: QuotaStatus, windows: QuotaWindow[]) {
  if (status === 'ok' && windows.some((window) => window.isBlocking && (percentage(window) ?? 100) <= 40)) {
    return { label: '紧张', tone: 'warning' } as const
  }
  return states[status] ?? states.error
}

const units: Record<string, string> = { credits: '积分', cards: '张', resets: '次', requests: '次', platform_units: '平台单位', tokens: '词元' }

export function amount(window: QuotaWindow) {
  const unit = units[window.unit] ?? ''
  if (window.isUnlimited) return '不限额'
  if (window.displayAmount) {
    return /^\d+(?:\.\d+)?$/.test(window.displayAmount) && unit ? `${window.displayAmount} ${unit}` : window.displayAmount
  }
  if (window.display?.amount) return [window.display.amount, window.display.currency || unit].filter(Boolean).join(' ')
  if (window.windowKind === 'spending_cap' && window.unit === 'cents' && window.used !== undefined) {
    return `已用 ${(window.used / 100).toFixed(2)}`
  }
  const percent = percentage(window)
  if (percent !== undefined && window.unit === 'basis_points') {
    return percent === 0 && window.status === 'ok' ? '剩余 <0.01%' : `剩余 ${Number(percent.toFixed(2))}%`
  }
  if (window.remaining !== undefined) return `剩余 ${window.remaining}${unit ? ` ${unit}` : ''}`
  if (window.used !== undefined) return `已用 ${window.used}${unit ? ` ${unit}` : ''}`
  return window.status === 'error' ? '暂无数据' : states[window.status]?.label ?? '暂无数据'
}
