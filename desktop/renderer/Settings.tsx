import { useState } from 'react'
import type { FormEvent } from 'react'
import { normalizeRelayUrl } from '../shared/helpers.ts'
import type { DesktopSnapshot, SetupInput } from '../shared/types.ts'
import { Icon, IconButton } from './ui.tsx'
import type { RunAction } from './ui.tsx'
import { UpdateSettings } from './Update.tsx'

const steps = ['验证公网连通性', '自动检测并配置本机 Agent Hooks', '开启后台常驻与开机自启']

export function Settings({ state, onDone, run }: { state: DesktopSnapshot; onDone: () => void; run: RunAction }) {
  const info = state.inspection
  const [form, setForm] = useState<SetupInput>(() => ({
    relayUrl: info?.relayUrl ?? '', token: '', deviceName: info?.deviceName || info?.defaultDeviceName || state.hostname,
    deviceId: info?.deviceId ?? '', dshSessionsDir: info?.dshSessionsDir ?? '',
    agyBinPath: info?.agyBinPath ?? '', agyProxyUrl: info?.agyProxyUrl ?? '',
  }))
  const [showToken, setShowToken] = useState(false)
  const [advanced, setAdvanced] = useState(false)
  const [submitted, setSubmitted] = useState(false)
  const [localError, setLocalError] = useState('')
  let preview = '', urlError = ''
  if (form.relayUrl.trim()) {
    try { preview = normalizeRelayUrl(form.relayUrl) } catch (e) { urlError = (e as Error).message }
  }
  const change = (key: Exclude<keyof SetupInput, 'antigravityUsageEnabled'>, value: string) => {
    setForm(previous => ({ ...previous, [key]: value }))
    setLocalError('')
    setSubmitted(false)
  }
  async function submit(event: FormEvent) {
    event.preventDefault()
    if (urlError || state.busy) return
    setSubmitted(true)
    setLocalError('')
    try {
      await window.vibeDesktop.configure(form)
      setForm(previous => ({ ...previous, token: '' }))
      onDone()
    } catch (error) { setLocalError((error as Error).message) }
  }
  const progress = submitted ? state.progress : null
  const error = localError || (progress?.phase === 'failed' ? progress.message : '') || state.error
  return <>
    <main className="scroll setup-content">
      <div className="intro"><h1>连接设置</h1><p>连接中转服务，将本机智能体的状态同步到灯上。</p></div>
      <form id="connection" onSubmit={submit} autoComplete="off">
        <fieldset disabled={state.busy}>
          <label htmlFor="relay">API 地址</label>
          <div className={'field ' + (urlError ? 'invalid' : '')}><Icon name="link" />
            <input id="relay" type="text" inputMode="url" className="mono" required spellCheck={false} value={form.relayUrl}
              placeholder="https://relay.example.com" onChange={e => change('relayUrl', e.target.value)}
              aria-invalid={Boolean(urlError)} aria-describedby="relay-preview" /></div>
          <p id="relay-preview" className={'hint preview ' + (urlError ? 'warning' : '')}>
            {urlError || (preview ? <>基址 <code>{preview}</code></> : '支持带路径前缀的 HTTP 或 HTTPS 地址。')}</p>

          <label htmlFor="token">访问令牌 <span className="label-aside">Token</span></label>
          <div className="field"><Icon name="key" /><input id="token" type={showToken ? 'text' : 'password'}
            className="mono" autoComplete="off" autoCapitalize="none" spellCheck={false} required={!info?.hasToken}
            placeholder={info?.hasToken ? '留空保留原令牌' : '输入设备的访问令牌'} value={form.token} onChange={e => change('token', e.target.value)} />
            <IconButton icon={showToken ? 'eyeOff' : 'eye'} label={showToken ? '隐藏令牌' : '显示令牌'} onClick={() => setShowToken(!showToken)} /></div>

          <label htmlFor="device-name">设备名称</label>
          <div className="field"><Icon name="device" /><input id="device-name" required maxLength={80}
            value={form.deviceName} onChange={e => change('deviceName', e.target.value)} placeholder="输入设备名称" /></div>
          <button className={'advanced-trigger ' + (advanced ? 'expanded' : '')} type="button" aria-expanded={advanced}
            aria-controls="advanced-fields" onClick={() => setAdvanced(!advanced)}><Icon name="down" size={13} />高级设置</button>
          {advanced && <div className="advanced" id="advanced-fields">
            <label htmlFor="device-id">设备标识</label>
            <div className="field"><input id="device-id" className="mono" value={form.deviceId}
              placeholder={info?.defaultDeviceId || '留空使用默认标识'} onChange={e => change('deviceId', e.target.value)} /></div>
            <label htmlFor="sessions">DeepSeek 会话目录</label>
            <div className="field"><input id="sessions" className="mono" value={form.dshSessionsDir}
              placeholder="留空自动检测，输入 off 关闭" onChange={e => change('dshSessionsDir', e.target.value)} /></div>
            <label htmlFor="agy-bin">agy 可执行路径</label>
            <div className="field"><input id="agy-bin" className="mono" spellCheck={false} value={form.agyBinPath}
              placeholder="留空自动检测 ~/.local/bin/agy 或 agy.exe" onChange={e => change('agyBinPath', e.target.value)} /></div>
            <label htmlFor="agy-proxy">agy 专用代理</label>
            <div className="field"><input id="agy-proxy" className="mono" inputMode="url" autoCapitalize="none" spellCheck={false}
              value={form.agyProxyUrl} aria-describedby="agy-proxy-hint" placeholder="留空继承系统代理，仅作用于 agy 子进程"
              onChange={e => change('agyProxyUrl', e.target.value)} /></div>
            <p className="hint" id="agy-proxy-hint">保存后密码自动脱敏，不影响中转直连</p>
          </div>}
        </fieldset>
      </form>
      <div className="steps" aria-label="自动适配进度" aria-live="polite">
        {steps.map((name, i) => {
          const done = progress && (i < progress.step || progress.phase === 'complete')
          const active = progress && i === progress.step && !done
          return <div key={name} className={'step ' + (done ? 'done' : active ? progress.phase : '')}>
            <span className="step-index">{done ? <Icon name="check" size={12} /> : i + 1}</span>
            <span>{name}</span>{active && progress.phase === 'working' && <span className="spinner" />}</div>
        })}
      </div>
      {progress?.phase === 'working' && <p role="status" className="hint">{progress.message}…</p>}
      {error && <p role="alert" className="error-box">{error}</p>}
      {state.error && <button className="text-button" type="button" disabled={state.busy}
        onClick={() => void run(() => window.vibeDesktop.refresh())}>重新检测</button>}
      <UpdateSettings state={state} run={run} />
    </main>
    <footer className="setup-footer"><button className="primary" type="submit" form="connection" disabled={state.busy || Boolean(urlError)}>
      {state.busy ? <><span className="spinner" />正在处理…</> : <>连接并自动适配<Icon name="arrow" size={17} /></>}</button></footer>
  </>
}
