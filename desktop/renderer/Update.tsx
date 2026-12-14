import { useState } from 'react'
import { buildMirrorUrl } from '../shared/update.ts'
import type { DesktopSnapshot, UpdateSettingsInput, UpdateState } from '../shared/types.ts'
import { Icon, Switch } from './ui.tsx'
import type { RunAction } from './ui.tsx'

const shortcut = 'https://gh-proxy.com/'
type UpdateProps = { state: DesktopSnapshot; run: RunAction }

function formatBytes(bytes: number) {
  if (bytes < 1024) return Math.round(bytes) + ' B'
  if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + ' KB'
  return (bytes / 1024 / 1024).toFixed(1) + ' MB'
}

function DownloadProgress({ update }: { update: UpdateState }) {
  const { downloadedBytes, totalBytes, speedBytesPerSec, usedMirror } = update
  const ratio = totalBytes > 0 ? Math.min(1, downloadedBytes / totalBytes) : undefined
  return <div className="update-progress">
    <div className="update-row">
      <span>下载中 <b className="mono">{ratio === undefined ? formatBytes(downloadedBytes) : Math.floor(ratio * 100) + '%'}</b></span>
      <span className="update-speed mono">{formatBytes(speedBytesPerSec)}/s</span>
      <span className="badge">{usedMirror ? '镜像加速' : 'GitHub 直连'}</span>
    </div>
    <progress aria-label="安装包下载进度" value={ratio} max={1} />
  </div>
}

export function UpdateBanner({ state, run }: UpdateProps) {
  const { phase, latestTag, installAction, manualHint, assetName } = state.update
  const api = window.vibeDesktop
  const manual = installAction === 'manual'
  if (!['available', 'downloading', 'verifying', 'ready', 'installing'].includes(phase)) return null
  return <div className={'update-banner update-row ' + phase} role="status">
    {phase === 'available' && <>
      <span className="update-label" title={latestTag}>发现新版本 <code>{latestTag}</code></span>
      <button className="small-button update-action" type="button" onClick={() => void run(() => api.downloadUpdate())}>立即更新</button>
    </>}
    {phase === 'downloading' && <DownloadProgress update={state.update} />}
    {(phase === 'verifying' || phase === 'installing') && <>
      <span className="spinner" />{phase === 'verifying' ? '正在校验文件完整性 (SHA-256)…' : '正在准备安装并重启…'}
    </>}
    {phase === 'ready' && <>
      <Icon name="check" size={15} />
      <span className="update-label">新版已就绪{manual && <small title={manualHint}>
        {assetName.endsWith('.zip') ? '解压后替换' : '需手动安装'}</small>}</span>
      <button className="small-button update-action" type="button" disabled={!manual && state.busy}
        onClick={() => void run(() => manual ? api.revealUpdateFile() : api.installUpdate())}>
        {manual ? '打开下载目录' : '安装并重启'}</button>
    </>}
  </div>
}

export function UpdateSettings({ state, run }: UpdateProps) {
  const { prefs, update } = state
  const api = window.vibeDesktop
  const [draft, setDraft] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const mirror = draft ?? prefs.updateMirrorUrl
  const locked = saving || ['checking', 'downloading', 'verifying', 'installing'].includes(update.phase)
  const manual = update.phase === 'ready' && update.installAction === 'manual'
  const deb = update.assetName.endsWith('.deb')
  const tag = update.latestTag || update.currentTag
  const example = 'https://github.com/' + update.repo + '/releases/download/' + encodeURIComponent(tag) + '/' +
    (update.assetName || 'Vibe-Light-macOS-arm64.zip')
  let url = '', error = ''
  try { url = buildMirrorUrl(example, mirror) } catch (e) { error = (e as Error).message }

  function save(patch: Partial<UpdateSettingsInput>) {
    if (locked) return
    // 切换开关沿用已保存的地址，保留尚在编辑的输入。
    const { updateSource, updateMirrorUrl, includePrerelease } = prefs
    setSaving(true)
    void run(async () => {
      await api.saveUpdateSettings({ updateSource, updateMirrorUrl, includePrerelease, ...patch })
      if (patch.updateMirrorUrl !== undefined) setDraft(null)
    }, patch.updateMirrorUrl !== undefined ? '镜像地址已保存。' : undefined).finally(() => setSaving(false))
  }

  return <section className="update-settings" aria-labelledby="update-heading">
    <div className="update-row">
      <h2 id="update-heading">在线更新与下载源</h2>
      {update.releaseUrl && <button type="button" className="text-button release-link"
        onClick={() => void run(() => api.openReleasePage())}>查看发布页<Icon name="arrow" size={13} /></button>}
    </div>
    <div className="update-version update-row">
      <span>当前版本</span><code title={update.currentTag}>{update.currentTag}</code>
      <button type="button" className="small-button" disabled={locked} onClick={() => void run(() => api.checkUpdate())}>
        {update.phase === 'checking' ? <><span className="spinner" />正在检查…</> : <><Icon name="refresh" size={12} />检查更新</>}
      </button>
    </div>
    {update.phase === 'up-to-date' && <p role="status" className="green update-row"><Icon name="check" size={14} />已是最新版本</p>}
    {update.phase === 'error' && <p role="alert" className="error-box">{update.error}</p>}
    <UpdateBanner state={state} run={run} />
    {manual && <div className="update-manual">
      {deb ? <>
        <div className="update-row"><span>在终端中运行以下命令</span>
          <button type="button" className="small-button" onClick={() => void run(() => api.copyUpdateCommand(), '安装命令已复制。')}>
            <Icon name="copy" size={12} />复制命令</button></div>
        <code>{update.manualHint}</code>
      </> : update.manualHint}
    </div>}
    <div className="source-label" id="source-label">下载源</div>
    <div className="update-sources" role="group" aria-labelledby="source-label">
      {(['github', 'mirror'] as const).map(source => <button key={source} type="button" disabled={locked}
        aria-pressed={prefs.updateSource === source} onClick={() => save({ updateSource: source })}>
        {source === 'github' ? 'GitHub 直连' : '使用镜像加速'}
      </button>)}
    </div>
    {prefs.updateSource === 'mirror' && <form className="mirror-form" autoComplete="off"
      onSubmit={event => {
        event.preventDefault()
        if (!error && mirror !== prefs.updateMirrorUrl) save({ updateMirrorUrl: mirror })
      }}>
      <div className="update-row">
        <label htmlFor="update-mirror">镜像地址</label>
        <button type="button" className="small-button mono" disabled={locked}
          title="填入常用镜像地址" onClick={() => setDraft(shortcut)}>{shortcut}</button>
      </div>
      <div className={'field ' + (error ? 'invalid' : '')}>
        <Icon name="link" size={15} />
        <input id="update-mirror" className="mono" inputMode="url" value={mirror} placeholder={shortcut}
          disabled={locked} spellCheck={false} autoCapitalize="none" onChange={e => setDraft(e.target.value)}
          aria-describedby="mirror-preview" aria-invalid={Boolean(error)} />
        <button type="submit" className="small-button" disabled={locked || Boolean(error) || mirror === prefs.updateMirrorUrl}>保存</button>
      </div>
      <p id="mirror-preview" className={'hint preview ' + (error ? 'warning' : '')}>
        {error || (mirror.trim() ? <>示例 <code>{url}</code></> : '可用 {url} 代表下载链接。地址留空时使用 GitHub 直连。')}
      </p>
      <p className="hint">优先从镜像下载，失败时自动回退到 GitHub 直连，下载完成后自动校验 SHA-256。</p>
    </form>}
    <div className="preview-option update-row">
      <span>接收预览版更新 (main)</span>
      <Switch label="接收预览版更新 (main)" checked={prefs.includePrerelease} disabled={locked}
        onClick={() => save({ includePrerelease: !prefs.includePrerelease })} />
    </div>
  </section>
}
