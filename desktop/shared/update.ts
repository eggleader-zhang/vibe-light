export const defaultUpdateRepo = 'eggleader-zhang/vibe-light'

export class UpdateError extends Error {}

export function validUpdateRepo(value: string): boolean {
  return /^[a-z0-9][a-z0-9-]*\/(?!\.{1,2}$)[a-z0-9_.-]+$/i.test(value)
}

export function normalizeMirrorUrl(raw: string): string {
  const value = raw.trim()
  if (!value) return ''
  if (/[\u0000-\u001f\u007f-\u009f\\]/.test(raw)) throw new UpdateError('镜像地址不能包含控制字符或反斜杠。')
  const authority = /^https?:\/\/([^/?#]+)/i.exec(value)?.[1]
  if (!authority || authority.includes('{url}')) throw new UpdateError('请填写以 http:// 或 https:// 开头的镜像地址。')
  let url: URL
  try { url = new URL(value.replaceAll('{url}', 'https://github.com/example')) }
  catch { throw new UpdateError('镜像地址格式无效，请检查域名和端口。') }
  if (url.username || url.password || authority.includes('@')) throw new UpdateError('镜像地址不能包含用户名或密码。')
  if (value.includes('{url}')) return value
  return value.endsWith('/') ? value : value + '/'
}

export function buildMirrorUrl(targetUrl: string, mirrorUrl: string): string {
  const prefix = normalizeMirrorUrl(mirrorUrl)
  return prefix.includes('{url}') ? prefix.replaceAll('{url}', () => targetUrl) : prefix + targetUrl
}

export function isSafeReleaseUrl(url: string, repo: string): boolean {
  if (!validUpdateRepo(repo) || /[\s\\\u0000-\u001f\u007f]|%(?:2e|2f|5c|00|0a|0d)/i.test(url)) return false
  const prefix = '/' + repo + '/releases'
  if (!url.startsWith('https://github.com' + prefix)) return false
  try {
    const parsed = new URL(url)
    return parsed.origin === 'https://github.com' && !parsed.username && !parsed.password &&
      (parsed.pathname === prefix || parsed.pathname.startsWith(prefix + '/'))
  } catch { return false }
}

interface SemVer { core: string[]; pre: string[] }
function semver(tag: string): SemVer | undefined {
  const match = /^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([\da-zA-Z-]+(?:\.[\da-zA-Z-]+)*))?(?:\+[\da-zA-Z-]+(?:\.[\da-zA-Z-]+)*)?$/.exec(tag)
  if (!match) return
  const pre = match[4]?.split('.') ?? []
  if (pre.some(part => /^0\d+$/.test(part))) return
  return { core: match.slice(1, 4), pre }
}

function comparePart(a: string, b: string) {
  const numeric = /^\d+$/.test(a)
  if (numeric !== /^\d+$/.test(b)) return numeric ? -1 : 1
  if (numeric && a.length !== b.length) return a.length > b.length ? 1 : -1
  return a === b ? 0 : a > b ? 1 : -1
}

function compareSemVer(a: SemVer, b: SemVer): number {
  for (let i = 0; i < 3; i++) {
    const diff = comparePart(a.core[i], b.core[i])
    if (diff) return diff
  }
  if (!a.pre.length || !b.pre.length) return Number(!a.pre.length) - Number(!b.pre.length)
  for (let i = 0; i < Math.min(a.pre.length, b.pre.length); i++) {
    const diff = comparePart(a.pre[i], b.pre[i])
    if (diff) return diff
  }
  return Math.sign(a.pre.length - b.pre.length)
}

function mainDate(tag: string) {
  return /^main-(\d{8})-[\da-f]+$/i.exec(tag)?.[1]
}

export function isSupportedReleaseTag(tag: string) {
  return Boolean(mainDate(tag) || semver(tag))
}

export function compareReleaseVersion(currentTag: string, currentVersion: string, candidateTag: string,
  candidatePrerelease: boolean): number {
  const current = currentTag.trim(), candidate = candidateTag.trim()
  if (current && current === candidate) return 0
  const from = mainDate(current), to = mainDate(candidate)
  if (to) {
    // 同一天的提交没有可排序的哈希，调用方先按发布时间选最新的一条。
    if (from) return to < from ? -1 : 1
    return candidatePrerelease ? 1 : 0
  }
  // 从预览版回到正式版时，必须高于构建时的基础版本，避免同版本来回切换。
  const installed = semver(current) ?? semver(currentVersion.trim())
  const next = semver(candidate)
  return installed && next ? compareSemVer(next, installed) : 0
}

export interface ReleaseAsset {
  name: string
  size?: number
  digest?: string | null
  browser_download_url?: string
}

export function pickPlatformAsset(assets: readonly ReleaseAsset[], platform: NodeJS.Platform, arch: string,
  options: { isAppImage: boolean; isWindowsInstalled: boolean }) {
  const setup = 'Vibe-Light-Windows-x64-Setup.exe', portable = 'Vibe-Light-Windows-x64-portable.zip'
  let names: string[] = []
  if (platform === 'darwin' && arch === 'arm64') names = ['Vibe-Light-macOS-arm64.zip']
  if (platform === 'win32' && arch === 'x64') names = options.isWindowsInstalled ? [setup, portable] : [portable, setup]
  if (platform === 'linux' && arch === 'x64') names = [options.isAppImage ? 'Vibe-Light-Linux-x64.AppImage' : 'Vibe-Light-Linux-x64.deb']
  const find = (name: string) => assets.find(asset => asset.name === name)
  return { asset: names.map(find).find(Boolean), sums: find('SHA256SUMS.txt') }
}

export function parseSha256Sums(content: string): Map<string, string> {
  const sums = new Map<string, string>()
  for (const line of content.split(/\r?\n/)) {
    const match = /^([a-f0-9]{64})[ \t]+\*?(.+)$/i.exec(line.trim())
    if (!match) continue
    const name = match[2].split(/[/\\]/).at(-1)
    if (name && !/[\u0000-\u001f]/.test(name)) sums.set(name, match[1].toLowerCase())
  }
  return sums
}
