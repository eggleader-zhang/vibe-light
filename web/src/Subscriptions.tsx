import { useState } from 'react'
import { AccountEditor, accountAuthLabel, proxyLabels } from './AccountEditor'
import { accountPath, errorMessage, request } from './api'
import type { Account, Provider } from './api'
import { dateLabel, quotaState } from './format'
import type { RefreshStatus, useHub } from './live'
import { ColorMark, EmptyState, ErrorNote, Icon, Modal } from './ui'
import type { IconName } from './ui'

type Editor = { kind: 'add' } | { kind: 'edit' | 'reauthorize' | 'delete'; account: Account }

export function Subscriptions({ providers, hub, now }: { providers: Provider[]; hub: ReturnType<typeof useHub>; now: number }) {
  const [editor, setEditor] = useState<Editor>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const accounts = hub.accounts ?? []
  const catalog = new Map(providers.map((provider) => [provider.id, provider]))

  async function change(task: () => Promise<unknown>, after?: () => void) {
    setBusy(true)
    setError('')
    try {
      await task()
      after?.()
      await hub.reloadAccounts()
    } catch (failure) {
      setError(errorMessage(failure, '无法修改账号'))
    } finally {
      setBusy(false)
    }
  }

  function move(index: number, direction: -1 | 1) {
    const ids = accounts.map((account) => account.id)
    const target = index + direction
    if (target < 0 || target >= ids.length) return
    const moving = ids[index]
    ids[index] = ids[target]
    ids[target] = moving
    void change(() => request('/accounts/reorder', { method: 'POST', body: { accountIds: ids } }))
  }

  const open = (target: Editor) => { setError(''); setEditor(target) }
  const close = () => { setError(''); setEditor(undefined) }

  return <>
    <div className="page-heading"><h1>订阅账号</h1>
      <button className="button primary" onClick={() => open({ kind: 'add' })} disabled={busy || providers.length === 0}>
        <Icon name="plus" />添加账号
      </button>
    </div>
    <ErrorNote message={hub.accountsError || (editor?.kind !== 'delete' ? error : '')} />
    {hub.accountsError && <button className="button secondary retry-button" onClick={() => void hub.reloadAccounts()}>重新读取</button>}
    {accounts.length === 0 ? <EmptyState icon="accounts" title={hub.accounts ? '暂无订阅账号' : '正在读取账号'} /> :
      <div className="account-list">
        {accounts.map((account, index) => <AccountRow key={account.id} account={account} provider={catalog.get(account.providerId)}
          busy={busy} first={index === 0} last={index === accounts.length - 1} refreshStatus={hub.status(now, account.id)}
          onEdit={(kind) => open({ kind, account })} onMove={(direction) => move(index, direction)}
          onRefresh={() => void hub.refresh(account.id)} onToggle={() => void change(() => request(accountPath(account.id), {
            method: 'PATCH', body: { enabled: !account.enabled },
          }))} />)}
      </div>}
    {editor?.kind === 'delete' && <Modal title="删除订阅账号" onClose={close} locked={busy}>
      <div className="form-stack"><p>删除「{editor.account.displayName}」及其已保存的授权和用量记录？</p>
        <ErrorNote message={error} />
        <div className="form-actions"><button className="button secondary" onClick={close} disabled={busy}>取消</button>
          <button className="button destructive" disabled={busy} onClick={() => void change(
            () => request(accountPath(editor.account.id), { method: 'DELETE' }), close,
          )}>{busy ? '正在删除…' : '确认删除'}</button></div>
      </div>
    </Modal>}
    {editor && editor.kind !== 'delete' && <AccountEditor kind={editor.kind} providers={providers} now={now}
      account={'account' in editor ? editor.account : undefined} onClose={close} onSave={(accountId) => {
        close()
        void hub.reloadAccounts()
        if (accountId) void hub.refresh(accountId)
      }} />}
  </>
}

function AccountRow({ account, provider, busy, first, last, refreshStatus, onEdit, onMove, onRefresh, onToggle }: {
  account: Account; provider?: Provider; busy: boolean; first: boolean; last: boolean; refreshStatus?: RefreshStatus;
  onEdit: (kind: 'edit' | 'reauthorize' | 'delete') => void; onMove: (direction: -1 | 1) => void;
  onRefresh: () => void; onToggle: () => void;
}) {
  const badge = quotaState(account.state.status, account.state.windows)
  return <article className="panel account-row">
    <div className="account-info">
      <div className="account-title"><ColorMark color={provider?.brandColor} /><h2>{account.displayName}</h2><span className={`badge ${badge.tone}`}>{badge.label}</span></div>
      <div className="account-meta">
        <span>{provider?.nameZh ?? account.providerId}</span><span>{accountAuthLabel(account, provider)}</span>
        {!!account.orgId && <span>工作区 {account.orgName || account.orgId}</span>}
      </div>
      <div className="account-meta">
        <span>代理 {proxyLabels[account.proxyMode]}</span>
        {account.proxyMode === 'custom' && !!account.proxyUrl && <span className="mono">{account.proxyUrl}</span>}
        <span>最近刷新 <time className="mono">{dateLabel(account.state.lastAttemptAt)}</time></span>
      </div>
      <p className="account-message">{account.state.lastError || account.state.message || (!account.hasCredential ? '尚未配置授权' : '')}</p>
      {refreshStatus && <p className={`refresh-feedback ${refreshStatus.tone}`} role="status">{refreshStatus.label}</p>}
    </div>
    <div className="account-controls">
      <button type="button" className="toggle-control" role="switch" aria-checked={account.enabled}
        aria-label={`${account.displayName}启用状态`} onClick={onToggle} disabled={busy}>
        <span className="switch-track" aria-hidden="true" /><span>{account.enabled ? '已启用' : '已停用'}</span>
      </button>
      <div className="account-buttons">
        <RowButton icon="up" label="上移" disabled={busy || first} onClick={() => onMove(-1)} />
        <RowButton icon="down" label="下移" disabled={busy || last} onClick={() => onMove(1)} />
        <RowButton icon="edit" label="编辑" disabled={busy || !provider} onClick={() => onEdit('edit')} />
        <RowButton icon="key" label="更新授权" disabled={busy || !provider} onClick={() => onEdit('reauthorize')} />
        <RowButton icon="refresh" label="刷新" disabled={busy || refreshStatus?.working} spin={refreshStatus?.working} onClick={onRefresh} />
        <RowButton icon="trash" label="删除" disabled={busy} onClick={() => onEdit('delete')} />
      </div>
    </div>
  </article>
}

function RowButton({ icon, label, onClick, disabled, spin }: {
  icon: IconName; label: string; onClick: () => void; disabled?: boolean; spin?: boolean;
}) {
  return <button className={`button secondary row-button ${icon === 'trash' ? 'danger-button' : ''}`} aria-label={label} title={label}
    onClick={onClick} disabled={disabled}><Icon name={icon} spin={spin} /><span>{label}</span></button>
}
