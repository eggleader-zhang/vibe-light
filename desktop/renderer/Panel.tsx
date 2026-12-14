import { sortAgents, trayKey } from '../shared/helpers.ts'
import type { DesktopSnapshot, Harness, HookInspection } from '../shared/types.ts'
import { Icon, IconButton, Switch } from './ui.tsx'
import type { IconName, RunAction } from './ui.tsx'
import { UpdateBanner } from './Update.tsx'

const harnessNames: Record<string, string> = { codex: 'Codex', antigravity: 'Antigravity', dsh: 'DeepSeek', zcode: 'ZCode' }
const lightNames = { yellow: '黄灯', red: '红灯', green: '绿灯', gray: '灰灯' }
function hookBadge(hook: HookInspection & { detected: boolean }, feature = true) {
  if (hook.pathMismatch) return '路径待刷新'
  if (hook.hooksInstalled) return feature ? '已自动适配' : '需开启 hooks'
  return hook.detected ? '未适配' : '未检测到'
}

export function Panel({ state, run, settings, openLogs, openZcode }: {
  state: DesktopSnapshot; run: RunAction; settings: () => void; openLogs: () => void; openZcode: () => void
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
          <div className="harness-row"><span className="harness-icon zcode"><Icon name="zcode" size={18} /></span>
            <span className="harness-name">ZCode</span>
            {hooks.zcode.hooksInstalled && <span className={'badge ' + (hooks.zcode.pathMismatch ? 'warn' : 'good')}>{hooks.zcode.pathMismatch ? '路径待刷新' : '已自动适配'}</span>}
            <button type="button" className="small-button" onClick={openZcode}>复制 / 配置</button></div>
        </div>}
      </section>
    </main>
    <footer className="panel-footer"><div className="autostart"><Switch label="开机自启" checked={state.autostart} disabled={busy}
      onClick={() => void run(() => window.vibeDesktop.setAutostart(!state.autostart))} />开机自启</div>
      {footButton('log', '查看日志', openLogs)}
      {footButton('refresh', '重新检测', () => void run(() => window.vibeDesktop.refresh(), '检测完成'), busy)}
      {footButton('exit', '退出', () => void run(() => window.vibeDesktop.quit()))}
    </footer>
  </>
}
