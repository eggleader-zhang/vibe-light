import { useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { redactLog, sortAgents, trayKey } from '../shared/helpers.ts'
import type { DesktopSnapshot, Harness, HookInspection } from '../shared/types.ts'
import { Icon, IconButton, Switch } from './ui.tsx'
import type { IconName, RunAction } from './ui.tsx'
import { UpdateBanner } from './Update.tsx'

const harnessNames: Record<string, string> = { codex: 'Codex', antigravity: 'Antigravity', dsh: 'DeepSeek', claude: 'Claude Code' }
const lightNames = { yellow: '黄灯', red: '红灯', green: '绿灯', gray: '灰灯' }
function hookBadge(hook: HookInspection & { detected: boolean }, feature = true) {
  if (hook.pathMismatch) return '路径待刷新'
  if (hook.hooksInstalled) return feature ? '已自动适配' : '需开启 hooks'
  return hook.detected ? '未适配' : '未检测到'
}

function syncTime(seconds: number) {
  const date = new Date(seconds * 1000)
  const time = date.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false })
  return date.toDateString() === new Date().toDateString() ? time : (date.getMonth() + 1) + '/' + date.getDate() + ' ' + time
}

function usageError(error: string) {
  const message = redactLog(error).replace(/\s+/g, ' ').trim()
  return <p className="warning">{message.length > 100 ? message.slice(0, 100) + '…' : message}</p>
}

function AntigravityUsage({ state, run }: { state: DesktopSnapshot; run: RunAction }) {
  const [pending, setPending] = useState<'toggle' | 'sync' | null>(null)
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    if (!copied) return
    const timer = setTimeout(() => setCopied(false), 1800)
    return () => clearTimeout(timer)
  }, [copied])

  const api = window.vibeDesktop
  const { inspection, prefs } = state
  const cli = inspection?.harnesses.antigravity
  const current = state.status?.antigravity
  const collecting = Boolean(current?.lastAttemptAt && !current.nextSyncAt)
  // 首次采集期间守护进程还没有完整的版本和登录信息，先沿用本机检测结果。
  const starting = current && !current.cliVersion && !current.lastError && !current.authStatus &&
    (collecting || (!current.lastAttemptAt && current.nextSyncAt > 0))
  const usage = starting ? undefined : current
  const enabled = usage?.enabled ?? inspection?.antigravityUsageEnabled ?? cli?.usageEnabled ?? current?.enabled
  const installed = usage?.cliInstalled ?? cli?.cliInstalled
  const version = usage?.cliVersion ?? cli?.cliVersion
  const supported = usage?.versionSupported ?? cli?.usageSupported
  const agy = <code>agy{version && ' ' + version}</code>
  const locked = state.busy || pending !== null
  const syncing = pending === 'sync' || collecting
  function act(action: 'toggle' | 'sync') {
    if (locked) return
    setPending(action)
    void run(() => action === 'toggle' ? api.setAntigravityUsage(!enabled) : api.syncAntigravityUsage())
      .finally(() => setPending(null))
  }

  let badge: string, detail: ReactNode
  let account: ReactNode
  let button = '立即同步'
  if (!enabled) {
    badge = '已关闭'
    detail = enabled === undefined ? '请更新本机代理以使用余量同步。'
      : <>开启后通过官方 <code>agy</code> CLI 定期同步 Antigravity 订阅余量。</>
  } else if (installed === false) {
    badge = '未检测到 CLI'
    detail = <>未检测到官方 <code>agy</code> CLI，可在高级设置指定路径。</>
    button = '立即检测'
  } else if (version && supported === false) {
    badge = '需升级 CLI'
    detail = <>{agy} 低于 v1.5.22，请在终端执行 <code>agy update</code>。</>
    button = '立即检测'
  } else if (usage?.authStatus === 'signed_out') {
    badge = '未登录'
    account = <>
      <p>检测到 {agy}，但当前未登录，请在本机终端执行 <code>agy login</code>。</p>
      {usage.lastError && usageError(usage.lastError)}
    </>
    detail = <button type="button" className="small-button" disabled={copied} onClick={() => void run(async () => {
      await api.copyAgyLoginCommand()
      setCopied(true)
    })}><Icon name={copied ? 'check' : 'copy'} size={12} />{copied ? '已复制' : '复制 agy login'}</button>
    button = '立即检测'
  } else if (usage?.lastError || usage?.authStatus === 'error') {
    badge = '同步异常'
    detail = usageError(usage.lastError || '无法读取 agy 登录状态，请重试。')
  } else if (usage?.authStatus === 'signed_in') {
    badge = usage.matched ? '已同步' : '待绑定'
    account = <div className="usage-account"><span title={usage.accountEmail}>{usage.accountEmail}</span>{agy}</div>
    detail = usage.matched ? <>
      <span className="green">已绑定 AI 中枢</span>
      <p>最近成功 {usage.lastSuccessAt ? syncTime(usage.lastSuccessAt) : '暂无'} · 下次同步 {usage.nextSyncAt
        ? syncTime(usage.nextSyncAt) : '待安排'}</p>
    </> : <p>已上报至 AI 中枢，请在 Web「账号设置」新增 Antigravity 账号并点选该邮箱。</p>
  } else {
    badge = syncing ? '同步中' : '待检测'
    detail = prefs.paused ? '已暂停上报，恢复后继续同步余量。' : <>{agy} · 等待获取登录状态和订阅余量。</>
    button = '立即检测'
  }

  const tone = badge === '已同步' ? 'good' : !enabled || syncing ? '' : 'warn'
  return <section className="usage-card" aria-label="订阅余量同步（官方 agy CLI）">
    <div className="usage-heading">
      <h2>Antigravity 余量同步</h2>
      <span className={'badge ' + tone} role="status">{badge}</span>
      <Switch label="Antigravity 余量同步" checked={Boolean(enabled)} disabled={locked || enabled === undefined}
        onClick={() => act('toggle')} />
    </div>
    {account}
    <div className="usage-detail">
      <div>{detail}</div>
      {enabled && <button type="button" className="small-button" disabled={locked || prefs.paused || syncing}
        onClick={() => act('sync')}>{syncing ? <><span className="spinner" />同步中…</> : <><Icon name="refresh" size={12} />{button}</>}</button>}
    </div>
  </section>
}

export function Panel({ state, run, settings, openLogs }: {
  state: DesktopSnapshot; run: RunAction; settings: () => void; openLogs: () => void
}) {
  const { status, inspection, prefs, busy } = state
  const connected = !prefs.paused && Boolean(status?.connected)
  const agents = prefs.paused ? [] : sortAgents(status?.agents ?? [])
  const counts = status?.counts
  const total = prefs.paused || !counts ? 0 : counts.waiting + counts.running + counts.idle
  const hooks = inspection?.harnesses
  const switchRow = (key: Harness, name: string, badge: string, enabled: boolean, detail?: string) =>
    <div className="harness-row" key={key}>
      <span className={'harness-icon ' + key}><Icon name={key} size={18} /></span>
      <div className="harness-name" title={detail}>{name}</div>
      <span className={'badge ' + (badge === '已自动适配' || badge === '自动监听中' ? 'good' : badge === '路径待刷新' || badge === '需开启 hooks' ? 'warn' : '')}>{badge}</span>
      <Switch label={name + ' 自动适配'} checked={enabled} disabled={busy}
        onClick={() => void run(() => window.vibeDesktop.setHarness(key, !enabled))} />
    </div>
  const connection = prefs.paused ? '已暂停上报' : connected ? '已连接' : '未连接'
  const empty = prefs.paused ? '已暂停上报' : connected ? '当前空闲' : '等待连接'
  const footButton = (icon: IconName, title: string, onClick: () => void, disabled = false) =>
    <button type="button" className="foot-button" disabled={disabled} onClick={onClick}><Icon name={icon} size={14} />{title}</button>
  return <>
    <main className="scroll panel-content">
      <header className="device-header"><div className="device-info">
        <div className="connection"><i className={'dot ' + (connected ? 'green' : 'gray')} />{connection}
          {connected && <span className="latency">· {status?.lastLatencyMs}ms</span>}</div>
        <h1 title={status?.deviceName || inspection?.deviceName}>{status?.deviceName || inspection?.deviceName || state.hostname}</h1>
      </div><div className="header-actions">
        <IconButton icon={prefs.paused ? 'play' : 'pause'} label={prefs.paused ? '恢复上报' : '暂停上报'} disabled={busy}
          onClick={() => void run(() => window.vibeDesktop.setPaused(!prefs.paused))} />
        <IconButton icon="settings" label="连接与更新设置" onClick={settings} />
      </div></header>
      <UpdateBanner state={state} run={run} />
      {(state.error || (!prefs.paused && state.statusError)) && <div className="error-box" role="alert">{state.error || state.statusError}</div>}

      <section className="live-section"><div className="section-heading"><h2>实时状态</h2><span className="count">{total} 活跃</span></div>
        {!agents.length ? <div className={'idle-card ' + (connected ? 'online' : '')}>
          <span className="lens"><span /></span><div><strong>{empty}</strong>
            <p>{prefs.paused ? '恢复上报后继续同步本机状态。' : connected ? '正在等待新的智能体会话。' : '连接就绪后将在这里显示会话。'}</p></div>
        </div> : <div className="agent-list">{agents.map(agent => {
          const key = trayKey(false, true, agent.state)
          return <article className={'agent-card ' + key} key={agent.harness + ':' + agent.sessionId}>
            <i className={'dot ' + key} /><div className="agent-body"><strong>{harnessNames[agent.harness] || agent.harness || '智能体'} · {agent.project || '未命名项目'}</strong>
              {agent.title && <p>{agent.title}</p>}{agent.detail && <small>{agent.detail}</small>}</div>
            <span className={'light-label ' + key}>{lightNames[key]}</span></article>
        })}</div>}
      </section>

      <section className="harness-section"><div className="section-heading"><h2>自动适配</h2></div>
        {hooks && <div className="harness-list">
          {switchRow('codex', 'Codex (Desktop / CLI)', hookBadge(hooks.codex, hooks.codex.featureHooksEnabled),
            hooks.codex.hooksInstalled && !hooks.codex.pathMismatch && hooks.codex.featureHooksEnabled, hooks.codex.hooksPath)}
          {switchRow('antigravity', 'Antigravity', hookBadge(hooks.antigravity),
            hooks.antigravity.hooksInstalled && !hooks.antigravity.pathMismatch, hooks.antigravity.hooksPath)}
          {switchRow('dsh', 'DeepSeek (dsh)', !hooks.dsh.enabled ? '已关闭' : hooks.dsh.detected ? '自动监听中' : '未检测到',
            hooks.dsh.enabled, hooks.dsh.sessionsDir)}
          {switchRow('claude', 'Claude Code (CLI)', hookBadge(hooks.claude),
            hooks.claude.hooksInstalled && !hooks.claude.pathMismatch, hooks.claude.hooksPath)}
        </div>}
      </section>
      <AntigravityUsage state={state} run={run} />
    </main>
    <footer className="panel-footer"><div className="autostart"><Switch label="开机自启" checked={state.autostart} disabled={busy}
      onClick={() => void run(() => window.vibeDesktop.setAutostart(!state.autostart))} />开机自启</div>
      {footButton('log', '查看日志', openLogs)}
      {footButton('refresh', '重新检测', () => void run(() => window.vibeDesktop.refresh(), '检测完成'), busy)}
      {footButton('exit', '退出', () => void run(() => window.vibeDesktop.quit()))}
    </footer>
  </>
}
