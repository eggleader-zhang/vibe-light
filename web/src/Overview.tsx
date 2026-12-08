import type { CSSProperties } from 'react'
import type { Account, Device, Provider, QuotaStatus, QuotaWindow, UsageSnapshot } from './api'
import { amount, dateLabel, deviceStates, duration, percentage, quotaState, timeLabel } from './format'
import type { RefreshStatus, useHub } from './live'
import { ColorMark, EmptyState, ErrorNote, Icon, PanelTitle } from './ui'

type Card = {
  id: string; providerId: string; name: string; status: QuotaStatus; lastSuccess: number;
  windows: QuotaWindow[]; message?: string; planName?: string;
}

function usageCards(accounts: Account[] | undefined, snapshot: UsageSnapshot | undefined): Card[] {
  if (accounts) {
    return accounts.filter((account) => account.enabled).map(({ id, providerId, displayName, state }) => ({
      id, providerId, name: displayName, status: state.status, lastSuccess: state.lastSuccessAt, windows: state.windows,
      message: state.lastError || state.message, planName: state.meta.planName,
    }))
  }
  return (snapshot?.subscriptions ?? []).map((item) => ({
    id: item.accountId, providerId: item.providerId, name: item.name, status: item.status,
    lastSuccess: item.lastUpdatedAt, windows: item.limits,
  }))
}

export function Overview({ hub, providers, now, onAccounts }: {
  hub: ReturnType<typeof useHub>; providers: Map<string, Provider>; now: number; onAccounts: () => void;
}) {
  const cards = usageCards(hub.accounts, hub.snapshot)
  const devices = hub.devices?.devices ?? []
  const online = devices.filter((device) => device.online).length
  const waiting = devices.reduce((total, device) => total + device.counts.waiting, 0)

  return <>
    <div className="page-heading"><h1>总览</h1><span className="page-context mono">{hub.snapshot ? `快照 ${timeLabel(hub.snapshot.generatedAt)}` : '正在同步快照'}</span></div>
    <section className="dashboard-section" aria-label="AI 订阅额度">
      <PanelTitle icon="pulse" aside={cards.length > 0 && <span className="muted">{cards.length} 个订阅</span>}>AI 订阅额度</PanelTitle>
      <ErrorNote message={hub.accountsError} />
      {cards.length > 0 ? <div className="card-grid">
        {cards.map((card) => <QuotaCard key={card.id} card={card} provider={providers.get(card.providerId)} now={now}
          refreshStatus={hub.status(now, card.id)} onRefresh={() => void hub.refresh(card.id)} />)}
      </div> : <EmptyState icon="accounts" title={hub.accounts || hub.snapshot ? '暂无启用的订阅' : '正在读取订阅额度'}>
        {(hub.accounts || hub.snapshot) && <button className="button secondary" onClick={onAccounts}>管理订阅</button>}
      </EmptyState>}
    </section>
    <section className="dashboard-section" aria-label="Vibe Coding 设备状态">
      <PanelTitle icon="monitor" aside={hub.devices && <span className="muted">{online} 台在线{waiting > 0 && <span className="waiting-count"> · {waiting} 个待确认</span>}</span>}>Vibe Coding 设备</PanelTitle>
      {devices.length > 0 ? <div className="card-grid devices-grid">
        {devices.map((device) => <DeviceCard key={device.deviceId} device={device} now={now} />)}
      </div> : <EmptyState icon="monitor" title={hub.devices ? '暂无设备上报' : '正在连接设备流'} />}
    </section>
  </>
}

function QuotaCard({ card, provider, now, refreshStatus, onRefresh }: {
  card: Card; provider?: Provider; now: number; refreshStatus?: RefreshStatus; onRefresh: () => void;
}) {
  const badge = quotaState(card.status, card.windows)
  return <article className="panel quota-card" style={{ '--provider-color': provider?.brandColor } as CSSProperties}>
    <header className="quota-card-header">
      <ColorMark color={provider?.brandColor} />
      <div className="quota-identity"><span className="provider-label">{provider?.nameZh ?? card.providerId}</span><h3>{card.name}</h3></div>
      <span className={`badge ${badge.tone}`}>{badge.label}</span>
    </header>
    <div className="quota-body">
      {card.planName && card.planName !== card.name && <p className="plan-label">{card.planName}</p>}
      {card.windows.length === 0 ? <p className="muted">暂无用量数据</p> : <ul className="quota-windows">
        {card.windows.map((window, index) => <QuotaLine key={`${window.windowId}-${index}`} window={window} now={now} />)}
      </ul>}
      {card.message && <p className={`quota-message ${badge.tone}`}>{card.message}</p>}
    </div>
    <footer className="quota-footer">
      <div><span className="muted">上次成功</span> <span className="mono">{dateLabel(card.lastSuccess)}</span>
        {refreshStatus && <div className={`refresh-feedback ${refreshStatus.tone}`} role="status">{refreshStatus.label}</div>}
      </div>
      <button className="button icon-button secondary" aria-label={`刷新 ${card.name}`} title="刷新此账号" onClick={onRefresh} disabled={refreshStatus?.working}>
        <Icon name="refresh" spin={refreshStatus?.working} />
      </button>
    </footer>
  </article>
}

function QuotaLine({ window, now }: { window: QuotaWindow; now: number }) {
  const remaining = percentage(window)
  const tone = window.status === 'rate_limited' || window.exceeded ? 'danger' : (remaining ?? 100) <= 40 ? 'warning' : 'normal'
  const usedMoney = window.windowKind === 'spending_cap' && window.unit === 'cents' && window.used !== undefined && window.limit !== undefined
    ? `已用 ${(window.used / 100).toFixed(2)} / ${(window.limit / 100).toFixed(2)} ${window.display?.currency ?? window.displayAmount?.match(/ [A-Z]{3}$/)?.[0].trim() ?? ''}`.trim()
    : undefined
  return <li className="quota-window">
    <div className="quota-metric"><span>{window.label || '额度'}</span><strong className="mono">{usedMoney || amount(window)}</strong></div>
    {remaining !== undefined && <div className={`quota-track ${tone}`} role="meter" aria-label={`${window.label || '额度'}剩余百分比`}
      aria-valuemin={0} aria-valuemax={100} aria-valuenow={Number(remaining.toFixed(2))}>
      <span style={{ width: `${remaining}%` }} />
    </div>}
    {!!window.resetAt && <div className="quota-timer mono" title={dateLabel(window.resetAt)}>
      {window.resetAt > now ? `${duration(window.resetAt - now)}后重置` : '已到重置时间'}
    </div>}
  </li>
}

function DeviceCard({ device, now }: { device: Device; now: number }) {
  const state = device.online ? device.state : 'offline'
  return <article className="panel device-card">
    <header className="device-header">
      <div className={`beacon beacon-${state}`} aria-hidden="true"><span /></div>
      <div className="device-identity"><h3>{device.deviceName || device.deviceId}</h3><span className={`device-state device-${state}`}>{deviceStates[state]}</span></div>
    </header>
    <div className="device-counts">
      <span className="device-waiting_input"><i />待确认 <strong>{device.counts.waiting}</strong></span>
      <span className="device-running"><i />运行 <strong>{device.counts.running}</strong></span>
      <span className="device-idle"><i />空闲 <strong>{device.counts.idle}</strong></span>
    </div>
    <div className="device-heartbeat"><span>最近心跳</span><time title={dateLabel(device.updatedAt)} className="mono">
      {device.updatedAt > 0 ? `${duration(now - device.updatedAt)}前` : '暂无'}
    </time></div>
    {device.agents.length > 0 && <details className="agent-list" open={state === 'waiting_input'}>
      <summary><span>活跃会话 <strong className="mono">{device.agents.length}</strong></span><Icon name="chevron" /></summary>
      <ul>
        {device.agents.map((agent, index) => <li key={`${agent.harness}-${agent.sessionId}-${index}`} className="agent-row">
          <div className="agent-main"><span className="harness mono">{harnessLabel(agent.harness)}</span><strong>{agent.project || '未命名项目'}</strong></div>
          {agent.title && <span className="agent-title">{agent.title}</span>}
          {agent.detail && <span className="agent-detail">{agent.detail}</span>}
          <div className="agent-status"><span className={`device-${agent.state}`}><i />{deviceStates[agent.state]}</span>
            {(agent.stateSince || agent.updatedAt) > 0 && <span className="mono">持续 {duration(now - (agent.stateSince || agent.updatedAt))}</span>}
          </div>
        </li>)}
      </ul>
    </details>}
  </article>
}

function harnessLabel(harness: string) {
  if (harness.toLowerCase() === 'antigravity') return 'AGY'
  return harness ? harness.toUpperCase() : '未知来源'
}
