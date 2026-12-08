import { StrictMode, useCallback, useEffect, useRef, useState } from 'react'
import type { FormEvent, MouseEvent } from 'react'
import { createRoot } from 'react-dom/client'
import { ApiError, errorMessage, request, sessionExpired } from './api'
import type { Provider } from './api'
import { duration } from './format'
import { useClock, useHub } from './live'
import { Overview } from './Overview'
import { Settings } from './Settings'
import { Subscriptions } from './Subscriptions'
import { Brand, ErrorNote, Icon } from './ui'
import './styles/base.css'
import './styles/layout.css'
import './styles/dashboard.css'
import './styles/forms.css'

const pages = [
  { path: '/', label: '总览', icon: 'overview' },
  { path: '/subscriptions', label: '订阅账号', icon: 'accounts' },
  { path: '/settings', label: '系统设置', icon: 'settings' },
] as const

type PanelPath = (typeof pages)[number]['path']
type Path = PanelPath | '/login'
type Session = { state: 'checking' | 'anonymous' } | { state: 'failed'; message: string } | { state: 'ready'; providers: Provider[] }

function currentPath(): Path {
  const path = window.location.pathname.replace(/\/+$/, '') || '/'
  return pages.find((item) => item.path === path)?.path ?? (path === '/login' ? '/login' : '/')
}

function App() {
  const [path, setPath] = useState(currentPath)
  const [session, setSession] = useState<Session>({ state: 'checking' })
  const destination = useRef<PanelPath>('/')
  const navigate = useCallback((next: Path, replace = false) => {
    if (window.location.pathname !== next) {
      if (replace) window.history.replaceState(null, '', next)
      else window.history.pushState(null, '', next)
    }
    setPath(next)
  }, [])

  const signOut = useCallback(() => {
    const current = currentPath()
    if (current !== '/login') destination.current = current
    setSession({ state: 'anonymous' })
    navigate('/login', true)
  }, [navigate])

  const probe = useCallback(async (signal?: AbortSignal) => {
    setSession({ state: 'checking' })
    try {
      const { providers } = await request<{ providers: Provider[] }>('/providers', { signal })
      if (signal?.aborted) return
      setSession({ state: 'ready', providers })
      if (currentPath() === '/login') navigate(destination.current, true)
    } catch (error) {
      if (signal?.aborted || (error instanceof ApiError && error.status === 401)) return
      setSession({ state: 'failed', message: errorMessage(error, '无法连接管理服务') })
    }
  }, [navigate])

  useEffect(() => {
    const controller = new AbortController()
    const followHistory = () => setPath(currentPath())
    window.addEventListener(sessionExpired, signOut)
    window.addEventListener('popstate', followHistory)
    void probe(controller.signal)
    return () => {
      window.removeEventListener(sessionExpired, signOut)
      window.removeEventListener('popstate', followHistory)
      controller.abort()
    }
  }, [probe, signOut])

  useEffect(() => {
    if (session.state === 'anonymous' && path !== '/login') navigate('/login', true)
    if (session.state === 'ready' && path === '/login') navigate(destination.current, true)
  }, [session.state, path, navigate])

  if (session.state === 'anonymous') return <Login onLogin={() => void probe()} />
  if (session.state === 'ready') return <ControlPanel path={path === '/login' ? '/' : path} providers={session.providers} navigate={navigate} onLogout={signOut} />
  return <main className="auth-page"><div className="panel auth-card">
    <Brand />
    <h1>管理台</h1>
    {session.state === 'checking' ? <p className="muted" role="status">正在检查登录状态…</p> : session.state === 'failed' && <>
      <ErrorNote message={session.message} /><button className="button primary" onClick={() => void probe()}>重试连接</button>
    </>}
  </div></main>
}

function Login({ onLogin }: { onLogin: () => void }) {
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState('')
  const [retryAt, setRetryAt] = useState(0)
  const now = useClock()
  const wait = Math.max(0, Math.ceil(retryAt - now))

  async function login(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = event.currentTarget
    const password = String(new FormData(form).get('password') ?? '')
    form.reset()
    setBusy(true)
    setMessage('')
    try {
      await request('/login', { method: 'POST', body: { password } })
      onLogin()
    } catch (error) {
      if (error instanceof ApiError && error.status === 429) {
        setMessage(error.retryAfter ? '' : '登录过于频繁，请稍后重试')
        setRetryAt(Date.now() / 1000 + error.retryAfter)
      } else {
        setMessage(error instanceof ApiError && error.status === 401 ? '管理员密码不正确' : errorMessage(error, '登录失败，请稍后重试'))
      }
    } finally {
      setBusy(false)
    }
  }

  return <main className="auth-page"><div className="panel auth-card">
    <Brand />
    <div><h1>登录管理台</h1><p className="muted">查看订阅额度与开发机状态</p></div>
    <form className="form-stack" onSubmit={(event) => void login(event)}>
      <label className="field"><span>管理员密码</span><input type="password" name="password" autoComplete="current-password"
        placeholder="输入管理员密码" required disabled={busy || wait > 0} /></label>
      <ErrorNote message={wait > 0 ? `登录过于频繁，请在 ${duration(wait)}后重试` : message} />
      <button className="button primary login-button" disabled={busy || wait > 0}>{busy ? '正在登录…' : '登录'}</button>
    </form>
  </div></main>
}

function ControlPanel({ path, providers, navigate, onLogout }: {
  path: PanelPath; providers: Provider[]; navigate: (page: PanelPath) => void; onLogout: () => void;
}) {
  const hub = useHub()
  const now = useClock()
  const [loggingOut, setLoggingOut] = useState(false)
  const [logoutError, setLogoutError] = useState('')
  const live = hub.usageConnection === 'live' && hub.deviceConnection === 'live'
  const retrying = hub.usageConnection === 'retrying' || hub.deviceConnection === 'retrying'
  const refresh = hub.status(now)

  async function logout() {
    setLoggingOut(true)
    setLogoutError('')
    try {
      await request('/logout', { method: 'POST' })
      onLogout()
    } catch (error) {
      setLogoutError(errorMessage(error, '退出登录失败'))
    } finally {
      setLoggingOut(false)
    }
  }

  function follow(event: MouseEvent<HTMLAnchorElement>, next: PanelPath) {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    navigate(next)
  }

  return <>
    <a className="skip-link" href="#main">跳到主要内容</a>
    <header className="topbar">
      <div className="topbar-inner">
        <a href="/" className="brand-link" aria-label="Home Hub 总览" onClick={(event) => follow(event, '/')}><Brand /></a>
        <nav className="navigation" aria-label="管理台导航">
          {pages.map((item) => <a className={path === item.path ? 'active' : ''} key={item.path} href={item.path}
            aria-current={path === item.path ? 'page' : undefined} onClick={(event) => follow(event, item.path)}>
            <Icon name={item.icon} /><span>{item.label}</span>
          </a>)}
        </nav>
        <div className="top-actions">
          <span className={`connection ${live ? 'is-live' : ''}`} role="status"><i aria-hidden="true" />{live ? '云端在线' : retrying ? '正在重连' : '正在连接'}</span>
          <button className="button secondary all-refresh" onClick={() => void hub.refresh()} disabled={refresh?.working} aria-label="全部刷新">
            <Icon name="refresh" spin={refresh?.working} /><span>全部刷新</span>
          </button>
          <button className="button icon-button ghost" onClick={() => void logout()} disabled={loggingOut} aria-label="退出登录" title="退出登录"><Icon name="logout" /></button>
        </div>
      </div>
    </header>
    <main className="page" id="main">
      {refresh && <div className={`global-refresh ${refresh.tone}`} role="status"><Icon name="refresh" spin={refresh.working} />{refresh.label}</div>}
      <ErrorNote message={logoutError} />
      {path === '/' && <Overview hub={hub} providers={new Map(providers.map((provider) => [provider.id, provider]))} now={now} onAccounts={() => navigate('/subscriptions')} />}
      {path === '/subscriptions' && <Subscriptions hub={hub} providers={providers} now={now} />}
      {path === '/settings' && <Settings />}
    </main>
  </>
}

const root = document.getElementById('root')
if (root) createRoot(root).render(<StrictMode><App /></StrictMode>)
