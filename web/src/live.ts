import { useCallback, useEffect, useRef, useState } from 'react'
import { adminPath, errorMessage, request } from './api'
import type { Account, DevicesSnapshot, RefreshPhase, UsageSnapshot } from './api'
import { isTerminal, phaseLabels } from './format'
import type { Tone } from './format'

type Connection = 'connecting' | 'live' | 'retrying'
type PhaseRecord = RefreshPhase & { receivedAt: number }
type RefreshRequest = { sentAt: number; requestId?: string; error?: string }

export interface RefreshStatus { label: string; tone: Tone; working: boolean }

export function useClock() {
  const [now, setNow] = useState(() => Date.now() / 1000)
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now() / 1000), 1000)
    return () => window.clearInterval(timer)
  }, [])
  return now
}

export function useHub() {
  const [snapshot, setSnapshot] = useState<UsageSnapshot>()
  const [devices, setDevices] = useState<DevicesSnapshot>()
  const [usageConnection, setUsageConnection] = useState<Connection>('connecting')
  const [deviceConnection, setDeviceConnection] = useState<Connection>('connecting')
  const [accounts, setAccounts] = useState<Account[]>()
  const [accountsError, setAccountsError] = useState('')
  const [requests, setRequests] = useState<Record<string, RefreshRequest>>({})
  const [phases, setPhases] = useState(() => new Map<string, PhaseRecord>())
  const [lastPhase, setLastPhase] = useState<PhaseRecord>()
  const accountFetch = useRef<AbortController | undefined>(undefined)

  const reloadAccounts = useCallback(async () => {
    accountFetch.current?.abort()
    const controller = new AbortController()
    accountFetch.current = controller
    try {
      const result = await request<{ accounts: Account[] }>('/accounts', { signal: controller.signal })
      if (controller.signal.aborted) return
      setAccounts(result.accounts)
      setAccountsError('')
    } catch (error) {
      if (!controller.signal.aborted) setAccountsError(errorMessage(error, '无法读取订阅账号'))
    }
  }, [])

  useEffect(() => {
    const usageStream = new EventSource(`${adminPath}/stream/usage`)
    const devicesStream = new EventSource(`${adminPath}/stream/devices`)
    const controller = new AbortController()
    let checkingSession = false
    function checkSession() {
      if (checkingSession) return
      checkingSession = true
      void request('/me', { signal: controller.signal }).catch(() => {}).finally(() => { checkingSession = false })
    }
    usageStream.onopen = () => setUsageConnection('live')
    devicesStream.onopen = () => setDeviceConnection('live')
    usageStream.onerror = () => { setUsageConnection('retrying'); checkSession() }
    devicesStream.onerror = () => { setDeviceConnection('retrying'); checkSession() }
    usageStream.addEventListener('usage_snapshot', (event: Event) => {
      const data = eventData<UsageSnapshot>(event)
      if (!data) return
      setSnapshot(data)
      void reloadAccounts()
    })
    usageStream.addEventListener('refresh_phase', (event: Event) => {
      const phase = eventData<RefreshPhase>(event)
      if (!phase || !phaseLabels[phase.phase]) return
      const record = { ...phase, receivedAt: Date.now() / 1000 }
      setLastPhase(record)
      setPhases((previous) => {
        const next = new Map(previous)
        next.delete(phase.requestId)
        next.set(phase.requestId, record)
        if (next.size > 128) {
          const oldest = next.keys().next()
          if (!oldest.done) next.delete(oldest.value)
        }
        return next
      })
      if (isTerminal(phase.phase)) void reloadAccounts()
    })
    devicesStream.addEventListener('snapshot', (event: Event) => {
      const data = eventData<DevicesSnapshot>(event)
      if (data) setDevices(data)
    })
    void reloadAccounts()
    return () => {
      usageStream.close()
      devicesStream.close()
      controller.abort()
      accountFetch.current?.abort()
    }
  }, [reloadAccounts])

  async function refresh(accountId = '') {
    const sentAt = Date.now() / 1000
    setRequests((previous) => ({ ...previous, [accountId]: { sentAt } }))
    let update: RefreshRequest
    try {
      const { requestId } = await request<{ requestId: string }>('/refresh', {
        method: 'POST', body: accountId ? { accountId } : {}, signal: AbortSignal.timeout(15000),
      })
      update = { sentAt, requestId }
    } catch (error) {
      update = { sentAt, error: errorMessage(error, '无法提交刷新') }
    }
    setRequests((previous) => previous[accountId]?.sentAt === sentAt ? { ...previous, [accountId]: update } : previous)
  }

  function status(now: number, accountId = ''): RefreshStatus | undefined {
    const job = requests[accountId]
    const phase = job?.requestId ? phases.get(job.requestId) : undefined
    if (job?.error && now - job.sentAt < 60) return { label: job.error, tone: 'danger', working: false }
    if (job && !job.error && now - (phase?.receivedAt ?? job.sentAt) < 90) return refreshStatus(phase)
    if (accountId === '' && lastPhase && now - lastPhase.receivedAt < 60) return refreshStatus(lastPhase)
  }

  return { snapshot, devices, accounts, accountsError, reloadAccounts, usageConnection, deviceConnection, refresh, status }
}

function eventData<T>(event: Event): T | undefined {
  if (!(event instanceof MessageEvent) || typeof event.data !== 'string') return
  try {
    return JSON.parse(event.data) as T
  } catch {
    return undefined
  }
}

function refreshStatus(event?: PhaseRecord): RefreshStatus {
  if (!event) return { label: '正在提交刷新', tone: 'neutral', working: true }
  return { ...phaseLabels[event.phase], working: !isTerminal(event.phase) }
}
