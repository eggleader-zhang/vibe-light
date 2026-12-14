import { createWriteStream } from 'node:fs'
import * as http from 'node:http'
import * as https from 'node:https'
import { pipeline } from 'node:stream/promises'
import { UpdateError } from '../shared/update.ts'

export type HttpRequest = (url: URL, options: http.RequestOptions) => http.ClientRequest
type Progress = (received: number, total: number, speed: number) => void

const timeout = 30000
const maxPackageSize = 2 * 1024 * 1024 * 1024

export class UpdateHttp {
  private request: HttpRequest
  private version: string
  private signal: AbortSignal

  constructor(version: string, env: NodeJS.ProcessEnv, signal: AbortSignal, request?: HttpRequest) {
    this.version = version
    this.signal = signal
    this.request = request ?? ((url, options) => {
      // 使用 Electron 内置 Node 的代理支持，只影响更新请求，并遵循 NO_PROXY。
      const transport = url.protocol === 'https:' ? https : http
      const config = { keepAlive: false, proxyEnv: env }
      return transport.request(url, { ...options, agent: new transport.Agent(config) })
    })
  }

  private send(url: URL, accept: string) {
    return new Promise<http.IncomingMessage>((resolve, reject) => {
      const request = this.request(url, {
        headers: { Accept: accept, 'User-Agent': 'Vibe-Light/' + this.version },
        signal: this.signal,
      })
      const expire = () => request.destroy(new UpdateError('更新请求超时，请检查网络连接。'))
      // 首包超时涵盖域名解析和连接建立，下载开始后仅限制连续空闲时间。
      const deadline = setTimeout(expire, timeout)
      request.setTimeout(timeout, expire)
      request.once('error', error => { clearTimeout(deadline); reject(error) })
      request.once('response', response => { clearTimeout(deadline); resolve(response) })
      request.end()
    })
  }

  private async get(target: string, accept: string) {
    let url = new URL(target)
    for (let redirects = 0; ; redirects++) {
      if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password) {
        throw new UpdateError('更新地址或重定向协议无效。')
      }
      const response = await this.send(url, accept)
      const status = response.statusCode ?? 0
      if (status === 200) return response
      response.destroy()
      const location = response.headers.location
      if (![301, 302, 303, 307, 308].includes(status) || !location) {
        throw new UpdateError('更新服务器返回 HTTP ' + status + '。')
      }
      if (redirects >= 5) throw new UpdateError('更新地址重定向次数过多。')
      url = new URL(location, url)
    }
  }

  async text(target: string, accept = 'text/plain', limit = 1024 * 1024) {
    const response = await this.get(target, accept)
    const chunks: Buffer[] = []
    let size = 0
    for await (const chunk of response) {
      size += chunk.length
      if (size > limit) throw new UpdateError('更新信息超过大小限制。')
      chunks.push(chunk)
    }
    return Buffer.concat(chunks).toString('utf8')
  }

  async download(url: string, path: string, expectedSize: number, progress: Progress) {
    const response = await this.get(url, 'application/octet-stream')
    const total = Number(response.headers['content-length']) || expectedSize
    let received = 0, previous = 0, last = performance.now()
    function report() {
      const now = performance.now()
      const speed = Math.round((received - previous) * 1000 / Math.max(1, now - last))
      progress(received, total, speed)
      last = now
      previous = received
    }
    await pipeline(response, async function* (source) {
      for await (const chunk of source) {
        received += chunk.length
        if (received > maxPackageSize) throw new UpdateError('安装包超过大小限制。')
        if (performance.now() - last >= 250) report()
        yield chunk
      }
    }, createWriteStream(path, { flags: 'wx', mode: 0o600 }), { signal: this.signal })
    if (!received) throw new UpdateError('下载的安装包为空。')
    if (received !== previous) report()
  }
}
