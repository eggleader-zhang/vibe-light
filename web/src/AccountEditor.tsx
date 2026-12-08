import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { accountPath, errorMessage, flowPath, request } from './api'
import type { Account, AuthMode, OAuthFlow, OAuthStatus, Provider, ProxyMode } from './api'
import { duration } from './format'
import { ErrorNote, Icon, Modal, writeClipboard } from './ui'

export const proxyLabels: Record<ProxyMode, string> = { inherit: '继承全局', direct: '直连', custom: '自定义代理' }
export const authLabels: Record<AuthMode, string> = { oauth: 'OAuth 设备授权', token: '访问令牌', api_key: 'API 密钥' }

export function accountAuthLabel(account: Account, provider?: Provider) {
  if (account.authMode === 'oauth') return 'OAuth 授权'
  return authLabels[provider?.authModes.includes('api_key') ? 'api_key' : 'token']
}

type EditorProps = {
  kind: 'add' | 'edit' | 'reauthorize'
  providers: Provider[]
  account?: Account
  now: number
  onClose: () => void
  onSave: (accountId?: string) => void
}

function initialMode(provider: Provider | undefined, account: Account | undefined): AuthMode {
  if (account?.authMode === 'oauth') return 'oauth'
  if (account?.authMode === 'token') return provider?.authModes.includes('api_key') ? 'api_key' : 'token'
  return provider?.defaultAuthMode ?? 'oauth'
}

export function AccountEditor({ kind, providers, account, now, onClose, onSave }: EditorProps) {
  const [providerId, setProviderId] = useState(account?.providerId ?? providers[0]?.id ?? '')
  const provider = providers.find((item) => item.id === providerId)
  const [mode, setMode] = useState(() => initialMode(provider, account))
  const [proxyMode, setProxyMode] = useState<ProxyMode>(account?.proxyMode || 'inherit')
  const [flow, setFlow] = useState<OAuthFlow>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const editing = kind === 'edit'

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!provider) return
    const form = event.currentTarget
    const fields = new FormData(form)
    const displayName = String(fields.get('displayName') ?? '').trim()
    const proxyUrl = String(fields.get('proxyUrl') ?? '').trim()
    const region = String(fields.get('region') ?? '')
    const secret = String(fields.get('credential') ?? '').trim()
    if (editing && !displayName) {
      setError('请输入显示名称')
      return
    }
    for (const input of form.querySelectorAll<HTMLInputElement>('input[type=password]')) input.value = ''

    setBusy(true)
    setError('')
    const common = { displayName: displayName || undefined, proxyMode, proxyUrl: proxyUrl || undefined }
    try {
      if (!editing && mode === 'oauth') {
        const result = await request<OAuthFlow>('/oauth/start', { method: 'POST', body: {
          ...common, providerId: provider.id, accountId: account?.id, region: region || undefined,
        } })
        setFlow(result)
        return
      }
      const manual = editing ? {} : { authMode: mode, region: region || undefined, [mode === 'api_key' ? 'apiKey' : 'token']: secret }
      const result = await request<Account>(account ? accountPath(account.id) : '/accounts', {
        method: account ? 'PATCH' : 'POST', body: { ...common, ...manual, providerId: account ? undefined : provider.id },
      })
      onSave(editing ? undefined : result.id)
    } catch (failure) {
      setError(errorMessage(failure, '无法保存账号'))
    } finally {
      setBusy(false)
    }
  }

  if (flow) return <OAuthDialog initial={flow} provider={provider} now={now} onClose={onClose} onSave={onSave} />

  const title = editing ? '编辑订阅账号' : kind === 'reauthorize' ? '更新账号授权' : '添加订阅账号'
  return <Modal title={title} onClose={onClose} locked={busy}>
    <form onSubmit={submit} className="form-stack">
      <label className="field"><span>供应商</span>
        <select value={providerId} disabled={!!account || busy} onChange={(event) => {
          const selected = providers.find((item) => item.id === event.target.value)
          if (selected) { setProviderId(selected.id); setMode(selected.defaultAuthMode) }
        }}>
          {providers.map((item) => <option key={item.id} value={item.id}>{item.nameZh}</option>)}
        </select>
      </label>
      {!editing && <label className="field"><span>认证方式</span>
        <select value={mode} onChange={(event) => setMode(event.target.value as AuthMode)} disabled={busy}>
          {provider?.authModes.map((value) => <option key={value} value={value}>{authLabels[value]}</option>)}
        </select>
      </label>}
      <label className="field"><span>显示名称</span>
        <input name="displayName" defaultValue={account?.displayName} placeholder={provider?.defaultDisplayName} maxLength={256} required={editing} />
      </label>
      {!editing && provider?.supportsRegion && <label className="field"><span>地区</span>
        <select name="region" key={provider.id} defaultValue={account ? '' : provider.defaultRegion}>
          {account && <option value="">沿用现有地区</option>}
          {provider.regions.map((region) => <option value={region.id} key={region.id}>{region.name}</option>)}
        </select>
      </label>}
      {!editing && mode !== 'oauth' && <label className="field" key={`${providerId}-${mode}`}><span>{authLabels[mode]}</span>
        <input name="credential" type="password" autoComplete="off" spellCheck={false} maxLength={8192} required />
      </label>}
      <label className="field"><span>代理模式</span>
        <select value={proxyMode} onChange={(event) => setProxyMode(event.target.value as ProxyMode)} disabled={busy}>
          {Object.entries(proxyLabels).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
        </select>
      </label>
      {proxyMode === 'custom' && <label className="field"><span>代理地址</span>
        <input name="proxyUrl" type="password" autoComplete="off" spellCheck={false} required={!account?.proxyUrl} placeholder="socks5h://代理主机:端口" />
        <span className="field-hint">{account?.proxyUrl ? `当前为 ${account.proxyUrl}，留空保留。` : '支持 HTTP、HTTPS、SOCKS5 和 SOCKS5H。'}</span>
      </label>}
      <ErrorNote message={error} />
      <div className="form-actions">
        <button type="button" className="button secondary" onClick={onClose} disabled={busy}>取消</button>
        <button className="button primary" disabled={busy || !provider}>{busy ? '正在处理…' : editing || mode !== 'oauth' ? '保存账号' : '获取设备验证码'}</button>
      </div>
    </form>
  </Modal>
}

const oauthLabels: Record<OAuthStatus, string> = {
  starting: '正在获取验证码', pending: '等待在供应商页面授权', awaiting_org: '请选择工作区', saving: '正在保存授权',
  authorized: '授权成功', expired: '验证码已过期', denied: '授权已被拒绝', failed: '授权失败', cancelled: '授权已取消',
}

function OAuthDialog({ initial, provider, now, onClose, onSave }: {
  initial: OAuthFlow; provider?: Provider; now: number; onClose: () => void; onSave: () => void;
}) {
  const [flow, setFlow] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [pollError, setPollError] = useState('')
  const [copyFeedback, setCopyFeedback] = useState('')
  const [nextPoll, setNextPoll] = useState(0)
  const path = flowPath(flow.flowId)
  const canCancel = flow.status === 'pending' || flow.status === 'awaiting_org' || flow.status === 'starting'
  const polling = canCancel || flow.status === 'saving'

  useEffect(() => {
    if (!polling || busy) return
    const controller = new AbortController()
    const interval = Math.max(1, flow.intervalSeconds || 2)
    const seconds = flow.expiresAt ? Math.min(interval, Math.max(1, flow.expiresAt - Date.now() / 1000 + 1)) : interval
    setNextPoll(Date.now() / 1000 + seconds)
    const timer = window.setTimeout(async () => {
      try {
        const result = await request<OAuthFlow>(path, { signal: controller.signal })
        if (controller.signal.aborted) return
        setFlow(result)
        setPollError('')
      } catch (failure) {
        if (controller.signal.aborted) return
        setPollError(errorMessage(failure, '无法读取授权状态，正在重试'))
        setFlow({ ...flow })
      }
    }, seconds * 1000)
    return () => { window.clearTimeout(timer); controller.abort() }
  }, [flow, path, polling, busy])

  async function takeAction(action: 'cancel' | 'select-org', body?: { orgId: string }) {
    setBusy(true)
    setError('')
    setCopyFeedback('')
    try {
      const result = await request<OAuthFlow>(`${path}/${action}`, { method: 'POST', body })
      setFlow(result)
      setPollError('')
      if (action === 'cancel') onClose()
    } catch (failure) {
      setError(errorMessage(failure, '无法完成授权操作'))
    } finally {
      setBusy(false)
    }
  }

  const close = () => {
    if (flow.status === 'authorized') onSave()
    else if (canCancel) void takeAction('cancel')
    else onClose()
  }
  const authUrl = flow.verificationUrlComplete || flow.verificationUrl
  const safeLink = authUrl && /^https?:\/\//i.test(authUrl) ? authUrl : undefined
  const showingCode = flow.status === 'pending' && flow.userCode

  return <Modal title={`${provider?.nameZh ?? '供应商'}授权`} onClose={close} locked={busy || flow.status === 'saving'}>
    <div className="form-stack">
      <div className="flow-heading" role="status">
        <span className={`badge ${flow.status === 'authorized' ? 'success' : polling ? 'neutral' : 'warning'}`}>{oauthLabels[flow.status]}</span>
        {polling && nextPoll > 0 && <span className="muted mono">{nextPoll <= now ? '正在检查授权' : `${duration(Math.ceil(nextPoll - now))}后检查`}</span>}
      </div>
      {flow.message && <p className="muted">{flow.message}</p>}
      {showingCode && <>
        <div className="device-code"><span>设备验证码</span><strong className="mono">{flow.userCode}</strong>
          <div className="flow-heading">
            <span className="muted mono">{duration(Math.ceil(flow.expiresAt - now))}后到期</span>
            <button type="button" className="button secondary" onClick={() => {
              void writeClipboard(flow.userCode ?? '').then(() => setCopyFeedback('已复制')).catch(() => setCopyFeedback('复制失败，请手动选择验证码'))
            }}><Icon name="copy" />复制验证码</button>
          </div>
        </div>
        {copyFeedback && <span className="muted" role="status">{copyFeedback}</span>}
        {safeLink && <a className="button primary flow-link" href={safeLink} target="_blank" rel="noopener noreferrer">打开授权页面<Icon name="arrow" /></a>}
      </>}
      {flow.status === 'awaiting_org' && <form className="form-stack" onSubmit={(event) => {
        event.preventDefault()
        const orgId = String(new FormData(event.currentTarget).get('orgId') ?? '')
        if (orgId) void takeAction('select-org', { orgId })
      }}>
        <label className="field"><span>工作区</span><select name="orgId" required defaultValue="">
          <option value="" disabled>选择要绑定的工作区</option>
          {flow.orgs?.map((org) => <option key={org.id} value={org.id}>{org.name || org.id}</option>)}
        </select></label>
        <button className="button primary" disabled={busy}>确认工作区</button>
      </form>}
      <ErrorNote message={error || pollError} />
      <div className="form-actions">
        {canCancel && <button className="button secondary" onClick={close} disabled={busy}>取消授权</button>}
        {!polling && <button className="button primary" onClick={close}>{flow.status === 'authorized' ? '完成' : '关闭'}</button>}
      </div>
    </div>
  </Modal>
}
