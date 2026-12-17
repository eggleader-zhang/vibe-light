import type { Agent, AgentState, TrayKey } from './types.ts'

const invalidRelay = 'API 地址必须包含有效的主机名，可使用 HTTP 或 HTTPS。'
const forbiddenRelay = 'API 地址不能包含用户名、密码、查询参数或片段。'
const byteEscape = (byte: number) => '%' + byte.toString(16).toUpperCase().padStart(2, '0')

function validAuthority(authority: string): boolean {
  const match = /^(\[[^\]]+\]|[^:[\]]+)(?::(\d+))?$/.exec(authority)
  if (!match || (match[2] && (+match[2] < 1 || +match[2] > 65535))) return false
  let host = match[1]
  if (host.startsWith('[')) {
    const [address, zone] = host.slice(1, -1).split(/%25(.*)/)
    if (zone === '' || !address.includes(':')) return false
    try { return Boolean(new URL('http://[' + address + ']').hostname) } catch { return false }
  }
  host = host.replace(/\.$/, '')
  if (new TextEncoder().encode(host).length > 253) return false
  if (/^(?:\d*\.){3}\d*$/.test(host)) {
    return host.split('.').every(part => /^(0|[1-9]\d{0,2})$/.test(part) && +part < 256)
  }
  return host.split('.').every(part => /^[\p{L}\p{Nd}\p{M}](?:[\p{L}\p{Nd}\p{M}-]*[\p{L}\p{Nd}\p{M}])?$/u.test(part)
    && new TextEncoder().encode(part).length <= 63)
}

function escapedPath(path: string): string {
  if (/%(?![\da-f]{2})/i.test(path)) throw new Error(invalidRelay)
  if (/^[\w.~!$&'()*+,;=:@%/\[\]-]*$/.test(path)) return path
  // 对应 Go 的 URL.EscapedPath：原始转义不可用时，按路径字节重新编码。
  const safe = /^[\w.~$&+,;=:@/-]$/
  return (path.match(/%[\da-f]{2}|./gisu) ?? []).map(char => {
    const bytes = char.length === 3 && char[0] === '%' ? [parseInt(char.slice(1), 16)] : new TextEncoder().encode(char)
    return Array.from(bytes, byte => safe.test(String.fromCharCode(byte)) ? String.fromCharCode(byte) : byteEscape(byte)).join('')
  }).join('')
}

function normalizeZone(zone: string): string {
  const safe = /^[\w.~!$&'"()*+,;=:<>\[\]-]$/
  return zone.replace(/%[\da-f]{2}|./gisu, part => {
    if (part[0] !== '%') {
      if (safe.test(part) || part.codePointAt(0)! > 127) return part
    } else if (part.length === 3) {
      const byte = parseInt(part.slice(1), 16)
      if (byte === 32 || byte === 37) return byteEscape(byte)
      const char = String.fromCharCode(byte)
      if (safe.test(char)) return char
    }
    throw new Error(invalidRelay)
  })
}

export function normalizeRelayUrl(input: string): string {
  const raw = input.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, '')
  if (/[?#]/.test(raw)) throw new Error(forbiddenRelay)
  const match = /^(https?):\/\/([^/]*)(\/.*)?$/is.exec(raw)
  if (!match || /[\u0000-\u001f\u007f]/.test(raw)) throw new Error(invalidRelay)
  if (match[2].includes('@')) throw new Error(forbiddenRelay)
  // 保留主机大小写、显式默认端口、代理前缀和已转义的路径分隔符。
  let host = match[2]
  if (!host.startsWith('[')) {
    if (/%(?:[0-7][0-9a-f])/i.test(host)) throw new Error(invalidRelay)
    try { host = decodeURIComponent(host) } catch { throw new Error(invalidRelay) }
  }
  if (!validAuthority(host)) throw new Error(invalidRelay)
  if (host.startsWith('[')) host = host.replace(/%25([^\]]+)\]/u, (_, zone: string) => '%25' + normalizeZone(zone) + ']')
  host = host.replace(/[^\x00-\x7f]/gu, ch => Array.from(new TextEncoder().encode(ch), byteEscape).join(''))
  const path = escapedPath(match[3] ?? '').replace(/\/+$/, '').replace(/(?:\/+api\/v1)+$/i, '')
  return match[1].toLowerCase() + '://' + host + path
}

export function stableBinaryPath(platform: string, home: string, localAppData?: string): string {
  if (platform === 'win32') {
    const root = (localAppData || home.replace(/[\\/]+$/, '') + '\\AppData\\Local').replaceAll('/', '\\')
    return root.replace(/\\+$/, '') + '\\VibeLight\\bin\\vibe-agent.exe'
  }
  return home.replace(/\/+$/, '') + '/.vibe-light/bin/vibe-agent'
}

const secretKey = '(?:[\\w.-]*[-_.])?(?:access[-_]?token|refresh[-_]?token|auth[-_]?token|api[-_]?token|api[-_]?key|token|secret|password)'
const jsonSecret = new RegExp('(["\\x27]' + secretKey + '["\\x27]\\s*:\\s*)("(?:\\\\.|[^"\\\\])*"|\\x27(?:\\\\.|[^\\x27\\\\])*\\x27)', 'gi')
const valueSecret = new RegExp('(\\b' + secretKey + '\\s*[=:]\\s*)(\\[已脱敏\\]|"(?:\\\\.|[^"\\\\])*"|\\x27[^\\x27]*\\x27|[^\\s&;,#\\]\\}"\\x27]+)', 'gi')
export function redactLog(input: string, secret?: string, proxyUrl?: string): string {
  const proxy = proxyUrl?.trim()
  let text = proxy ? input.replaceAll(proxy, '[已脱敏]') : input
  text = text.replace(/:\/\/[^/?#\s"]*@/g, '://***@')
  if (secret) text = text.replaceAll(secret, '[已脱敏]')
  // 代理错误也可能单独回显用户名、密码，或先解码再回显。
  const credentials = proxy && /^(?:[a-z][\w+.-]*:\/\/)?([^/?#\s]+)@/i.exec(proxy)?.[1]
  const secrets = new Set<string>()
  if (credentials) {
    const colon = credentials.indexOf(':')
    const parts = colon < 0 ? [credentials] : [credentials.slice(0, colon), credentials.slice(colon + 1)]
    for (const part of parts) {
      if (!part) continue
      secrets.add(part)
      try { secrets.add(decodeURIComponent(part)) } catch { /* 非法转义仅匹配原文。 */ }
    }
  }
  // 带分隔符的凭据先整体替换，普通单词在识别完令牌字段后再替换，避免破坏字段名。
  const values = [...secrets].sort((a, b) => b.length - a.length)
  for (const value of values) if (/[^\w.-]/.test(value)) text = text.replaceAll(value, '[已脱敏]')
  text = text.replace(/(\bBearer[ \t]+)(?:\[已脱敏\]|[^\s"'&,;\]}]+)/gi, '$1[已脱敏]')
    .replace(jsonSecret, '$1"[已脱敏]"').replace(valueSecret, '$1[已脱敏]')
  for (const value of values) {
    if (!/^[\w.-]+$/.test(value)) continue
    const pattern = /^[a-z0-9]{1,7}$/i.test(value) ? new RegExp('\\b' + value + '\\b', 'g') : value
    text = text.replaceAll(pattern, '[已脱敏]')
  }
  return text
}

export function trayKey(paused: boolean, connected: boolean, state?: AgentState): TrayKey {
  if (paused || !connected) return 'gray'
  return state === 'waiting_input' ? 'yellow' : state === 'running' ? 'red' : state === 'idle' ? 'green' : 'gray'
}
const priority: Record<AgentState, number> = { waiting_input: 3, running: 2, idle: 1, offline: 0 }
export function sortAgents(agents: readonly Agent[]): Agent[] {
  // 时间相同的会话沿用代理快照的次序。
  return agents.filter(agent => agent.state !== 'offline').sort((a, b) =>
    priority[b.state] - priority[a.state] || b.updatedAt - a.updatedAt)
}

export function linuxAutostartEntry(executable: string, args: readonly string[] = []): string {
  function quote(argument: string) {
    if (/[\r\n\0]/.test(argument)) throw new Error('启动路径含有无效字符。')
    // Exec 先按桌面项规则解码，再按命令参数规则解码，百分号也需要双写。
    return '"' + argument.replace(/["`$\\]/g, '\\$&').replaceAll('\\', '\\\\').replaceAll('%', '%%') + '"'
  }
  return ['[Desktop Entry]', 'Type=Application', 'Name=Vibe Light',
    'Exec=' + [executable, ...args].map(quote).join(' ') + ' --hidden',
    'Terminal=false', 'X-GNOME-Autostart-enabled=true', ''].join('\n')
}

export interface Rect { x: number; y: number; width: number; height: number }
export function panelBounds(anchor: Rect, area: Rect, preferred = { width: 410, height: 640 }): Rect {
  const width = Math.min(area.width, preferred.width)
  const height = Math.min(area.height, preferred.height)
  const gap = 6
  const centerX = anchor.x + anchor.width / 2
  const centerY = anchor.y + anchor.height / 2
  let x = centerX - width / 2
  let y = centerY < area.y + area.height / 2 ? anchor.y + anchor.height + gap : anchor.y - height - gap
  if ((centerX <= area.x || centerX >= area.x + area.width) && centerY > area.y && centerY < area.y + area.height) {
    x = centerX <= area.x ? anchor.x + anchor.width + gap : anchor.x - width - gap
    y = centerY - height / 2
  }
  return {
    x: Math.round(Math.max(area.x, Math.min(x, area.x + area.width - width))),
    y: Math.round(Math.max(area.y, Math.min(y, area.y + area.height - height))),
    width, height,
  }
}
