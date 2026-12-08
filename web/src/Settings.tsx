import { useEffect, useState, useRef } from 'react'
import type { FormEvent } from 'react'
import { errorMessage, request } from './api'
import type { ProxyTest, Settings as SettingsValue } from './api'
import { ErrorNote, Icon, PanelTitle, writeClipboard } from './ui'

const presets = [
  ['ChatGPT', 'https://chatgpt.com'],
  ['OpenCode', 'https://opencode.ai'],
  ['DeepSeek', 'https://api.deepseek.com'],
] as const

export function Settings() {
  const [settings, setSettings] = useState<SettingsValue>()
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    void request<SettingsValue>('/settings', { signal: controller.signal }).then(setSettings).catch((failure) => {
      if (!controller.signal.aborted) setError(errorMessage(failure, '无法读取系统设置'))
    })
    return () => controller.abort()
  }, [attempt])

  return <>
    <div className="page-heading"><h1>系统与中继设置</h1></div>
    <ErrorNote message={error} />
    {error && <button className="button secondary retry-button" onClick={() => { setError(''); setAttempt((count) => count + 1) }}>重新读取</button>}
    {!settings && !error && <p className="muted" role="status">正在读取设置…</p>}
    {settings && <div className="settings-grid">
      <ProxySettings current={settings.globalProxyUrl} />
      <RefreshSettings initial={settings} />
    </div>}
    <ConnectionGuide />
  </>
}

function ProxySettings({ current }: { current: string }) {
  const [savedUrl, setSavedUrl] = useState(current)
  const [target, setTarget] = useState('')
  const [testing, setTesting] = useState('')
  const [saving, setSaving] = useState(false)
  const [feedback, setFeedback] = useState('')
  const [error, setError] = useState('')
  const [result, setResult] = useState<ProxyTest>()
  const proxy = useRef<HTMLInputElement>(null)

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const globalProxyUrl = proxy.current?.value.trim() ?? ''
    setSaving(true)
    setFeedback('')
    setError('')
    setResult(undefined)
    if (proxy.current) proxy.current.value = ''
    try {
      const next = await request<SettingsValue>('/settings', { method: 'PUT', body: { globalProxyUrl } })
      setSavedUrl(next.globalProxyUrl)
      setFeedback('代理设置已保存')
    } catch (failure) {
      setError(errorMessage(failure, '无法保存代理设置'))
    } finally {
      setSaving(false)
    }
  }

  async function test(targetUrl: string) {
    if (!targetUrl) return
    setTesting(targetUrl)
    setResult(undefined)
    setError('')
    setFeedback('')
    try {
      const selected = proxy.current?.value.trim()
      setResult(await request<ProxyTest>('/proxy/test', {
        method: 'POST', body: { targetUrl, proxyUrl: selected || undefined }, acceptedErrors: [400, 502],
      }))
    } catch (failure) {
      setError(errorMessage(failure, '无法发起连通性测试'))
    } finally {
      setTesting('')
    }
  }

  return <section className="panel settings-panel">
    <PanelTitle icon="link">出站代理</PanelTitle>
    <form className="form-stack" onSubmit={(event) => void save(event)}>
      <label className="field"><span>全局代理地址</span>
        <input ref={proxy} type="password" autoComplete="off" spellCheck={false} placeholder="http://代理主机:端口" />
        <span className="field-hint">当前使用 <span className="mono">{savedUrl || '直连'}</span>。保存空白地址将切换为直连。</span>
        <span className="field-hint">支持 HTTP、HTTPS、SOCKS5 和 SOCKS5H。</span>
      </label>
      <div><button className="button primary" disabled={saving || !!testing}>{saving ? '正在保存…' : '保存代理'}</button></div>
    </form>
    <div className="proxy-test form-stack">
      <div><h3>连通性测试</h3><p className="muted">使用输入的新代理地址，留空时测试当前配置。</p></div>
      <div className="preset-buttons">
        {presets.map(([label, url]) => <button key={url} className="button secondary" onClick={() => void test(url)}
          disabled={!!testing || saving}>{label}</button>)}
      </div>
      <form className="test-form" onSubmit={(event) => { event.preventDefault(); void test(target.trim()) }}>
        <label className="field"><span>自定义测试地址</span><input type="url" value={target} onChange={(event) => setTarget(event.target.value)}
          placeholder="https://example.com" spellCheck={false} required /></label>
        <button className="button secondary" disabled={!!testing || saving}>开始测试</button>
      </form>
      <ErrorNote message={error} />
      {feedback && <p className="notice success" role="status">{feedback}</p>}
      {testing && <p className="muted" role="status">正在测试连接…</p>}
      {result && <p className={`notice ${result.error ? 'notice-error' : 'success'}`} role="status">
        {result.error || '已连接测试目标'}{result.statusCode > 0 && <span className="mono"> · HTTP {result.statusCode}</span>}
        {(result.statusCode > 0 || result.latencyMs > 0) && <span className="mono"> · {result.latencyMs} ms</span>}
      </p>}
    </div>
  </section>
}

function RefreshSettings({ initial }: { initial: SettingsValue }) {
  const [enabled, setEnabled] = useState(initial.autoRefreshEnabled)
  const [minutes, setMinutes] = useState(String(initial.autoRefreshMinutes))
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [feedback, setFeedback] = useState('')

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setSaving(true)
    setError('')
    setFeedback('')
    try {
      const settings = await request<SettingsValue>('/settings', {
        method: 'PUT', body: { autoRefreshEnabled: enabled, autoRefreshMinutes: Number(minutes) },
      })
      setEnabled(settings.autoRefreshEnabled)
      setMinutes(String(settings.autoRefreshMinutes))
      setFeedback('自动刷新设置已保存')
    } catch (failure) {
      setError(errorMessage(failure, '无法保存自动刷新设置'))
    } finally {
      setSaving(false)
    }
  }

  return <section className="panel settings-panel">
    <PanelTitle icon="refresh">自动刷新</PanelTitle>
    <form className="form-stack" onSubmit={(event) => void save(event)}>
      <button type="button" className="toggle-control" role="switch" aria-checked={enabled} onClick={() => setEnabled(!enabled)} disabled={saving}>
        <span className="switch-track" aria-hidden="true" /><span>后台自动刷新</span>
      </button>
      <label className="field"><span>刷新间隔（分钟）</span>
        <input className="mono" type="number" min="1" step="1" required value={minutes} disabled={saving}
          onChange={(event) => setMinutes(event.target.value)} />
      </label>
      <ErrorNote message={error} />
      {feedback && <p className="notice success" role="status">{feedback}</p>}
      <div><button className="button primary" disabled={saving}>{saving ? '正在保存…' : '保存刷新设置'}</button></div>
    </form>
  </section>
}

function ConnectionGuide() {
  const origin = window.location.origin
  const esp = `#pragma once

// 将服务地址与设备查看密钥填入固件的本地配置。
static const char homeHubCloudOrigin[] = ${JSON.stringify(origin)};
static const char homeHubDeviceToken[] = "<你的 HUB_DEVICE_TOKEN>";`
  const config = JSON.stringify({
    relayUrl: origin, token: '<你的 HUB_INGEST_TOKEN>', deviceId: '<开发机标识>', deviceName: '我的开发机',
    socketPath: '/tmp/vibe-agent.sock',
  }, null, 2)
  const agent = `# 在仓库根目录执行，先替换上报密钥和设备标识。
mkdir -p bin "$HOME/.config/vibe-agent"
go build -o bin/vibe-agent ./cmd/vibe-agent

if [ ! -e "$HOME/.config/vibe-agent/config.json" ]; then
  (umask 077; cat > "$HOME/.config/vibe-agent/config.json" <<'VIBE_CONFIG'
${config}
VIBE_CONFIG
  )
fi

./bin/vibe-agent install --all
./bin/vibe-agent daemon`

  return <section className="dashboard-section guide" aria-label="接入指南">
    <PanelTitle icon="shield">接入指南</PanelTitle>
    <div className="settings-grid">
      <Snippet title="ESP32 本地配置" name="home_hub_cloud_local.h" data={esp} />
      <Snippet title="开发机配置与安装" name="vibe-agent" data={agent} />
    </div>
  </section>
}

function Snippet({ title, name, data }: { title: string; name: string; data: string }) {
  const [status, setStatus] = useState('')
  return <article className="panel snippet">
    <header><div><h3>{title}</h3><span className="muted mono">{name}</span></div>
      <button className="button secondary" onClick={() => {
        void writeClipboard(data).then(() => setStatus('已复制')).catch(() => setStatus('复制失败，请手动选择内容'))
      }}><Icon name="copy" />复制</button>
    </header>
    <pre tabIndex={0}><code>{data}</code></pre>
    {status && <p className="muted" role="status">{status}</p>}
  </article>
}
