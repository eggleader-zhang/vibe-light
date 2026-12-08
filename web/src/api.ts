export type AuthMode = 'oauth' | 'token' | 'api_key'
export type ProxyMode = 'inherit' | 'direct' | 'custom'
export type QuotaStatus = 'ok' | 'stale' | 'auth_required' | 'rate_limited' | 'error'

export interface Provider {
  id: string
  nameZh: string
  nameEn: string
  brandColor: string
  authModes: AuthMode[]
  defaultAuthMode: AuthMode
  defaultDisplayName: string
  supportsRegion: boolean
  regions: { id: string; name: string }[]
  defaultRegion?: string
  supportsOrg: boolean
}

export interface QuotaWindow {
  windowId: string
  label: string
  windowKind: string
  unit: string
  status: QuotaStatus
  used?: number
  limit?: number
  remaining?: number
  percentRemainingBp?: number
  resetAt?: number
  exceeded?: boolean
  poolId?: string
  isBlocking: boolean
  isUnlimited: boolean
  displayAmount?: string
  display?: { amount?: string; currency?: string }
}

export interface UsageSnapshot {
  schemaVersion: number
  snapshotId: number
  generatedAt: number
  subscriptions: {
    providerId: string
    accountId: string
    name: string
    status: QuotaStatus
    lastUpdatedAt: number
    limits: QuotaWindow[]
  }[]
}

export interface Account {
  id: string
  providerId: string
  displayName: string
  authMode: 'oauth' | 'token'
  enabled: boolean
  sortOrder: number
  proxyMode: ProxyMode
  proxyUrl: string
  orgId: string
  orgName: string
  hasCredential: boolean
  state: {
    status: QuotaStatus
    message?: string
    lastSuccessAt: number
    lastAttemptAt: number
    lastError?: string
    windows: QuotaWindow[]
    meta: { planName?: string }
  }
}

export type Phase = 'waiting' | 'querying' | 'transferring' | 'done' | 'auth_required' | 'partial' | 'failed'
export interface RefreshPhase { requestId: string; phase: Phase }

export type DeviceState = 'waiting_input' | 'running' | 'idle' | 'offline'
export interface Agent {
  sessionId: string
  harness: string
  project: string
  title: string
  state: DeviceState
  detail: string
  updatedAt: number
  stateSince: number
}

export interface Device {
  deviceId: string
  deviceName: string
  online: boolean
  state: DeviceState
  counts: { waiting: number; running: number; idle: number }
  updatedAt: number
  agents: Agent[]
}

export interface DevicesSnapshot { serverTime: number; devices: Device[] }

export type OAuthStatus = 'starting' | 'pending' | 'awaiting_org' | 'saving' | 'authorized' | 'expired' | 'denied' | 'failed' | 'cancelled'
export interface OAuthFlow {
  flowId: string
  providerId: string
  status: OAuthStatus
  verificationUrl?: string
  verificationUrlComplete?: string
  userCode?: string
  intervalSeconds: number
  expiresAt: number
  accountId?: string
  orgs?: { id: string; name: string }[]
  message?: string
}

export interface Settings {
  globalProxyUrl: string
  autoRefreshEnabled: boolean
  autoRefreshMinutes: number
}

export interface ProxyTest { latencyMs: number; statusCode: number; error?: string }

export const adminPath = '/api/admin'
export const sessionExpired = 'hub-session-expired'

export class ApiError extends Error {
  constructor(message: string, readonly status: number, readonly retryAfter: number) {
    super(message)
  }
}

interface RequestOptions {
  method?: 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE'
  body?: unknown
  signal?: AbortSignal
  acceptedErrors?: readonly number[]
}

export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const { method, body, signal, acceptedErrors } = options
  const response = await fetch(adminPath + path, {
    method, signal, cache: 'no-store', credentials: 'same-origin',
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  signal?.throwIfAborted()
  if (response.status === 401 && path !== '/login') {
    window.dispatchEvent(new Event(sessionExpired))
  }
  if (response.status === 204) return undefined as T

  const data = await response.json().catch(() => null)
  if (!response.ok && !acceptedErrors?.includes(response.status)) {
    const retry = response.headers.get('Retry-After')
    const wait = retry && !/^\d+$/.test(retry) ? Math.ceil((Date.parse(retry) - Date.now()) / 1000) : Number(retry)
    const message = typeof data?.error === 'string' ? data.error : '请求未成功，请稍后重试'
    throw new ApiError(message, response.status, Number.isFinite(wait) ? Math.max(0, wait) : 0)
  }
  if (data === null) throw new Error('服务响应格式无效')
  return data as T
}

export function errorMessage(error: unknown, fallback = '连接失败，请稍后重试') {
  return error instanceof ApiError ? error.message : fallback
}

export function flowPath(id: string) {
  return `/oauth/${encodeURIComponent(id)}`
}

export function accountPath(id: string) {
  return `/accounts/${encodeURIComponent(id)}`
}
