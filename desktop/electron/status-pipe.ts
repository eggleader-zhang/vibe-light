import type { Readable, Writable } from 'node:stream'
import type { StatusSnapshot } from '../shared/types.ts'

interface Pending {
  id: number
  request: Promise<StatusSnapshot>
  finish: (status: StatusSnapshot) => void
  fail: (error: Error) => void
  timer: NodeJS.Timeout
}

/** 每次查询从托管进程读取新快照。状态专用输出不得落入普通代理日志。 */
export class StatusPipe {
  private readonly input: Writable
  private pending?: Pending
  private id = 0
  private closed = false
  private buffer = Buffer.alloc(0)

  constructor(input: Writable, output: Readable) {
    this.input = input
    output.on('data', (chunk: Buffer) => this.receive(chunk))
    output.once('end', () => this.close())
    output.on('error', () => this.close())
    input.on('error', () => this.close())
  }

  read(): Promise<StatusSnapshot> {
    if (this.closed) return Promise.reject(new Error('本机代理状态通道已关闭。'))
    if (this.pending) return this.pending.request
    const id = ++this.id
    let finish!: Pending['finish']
    let fail!: Pending['fail']
    const request = new Promise<StatusSnapshot>((resolve, reject) => {
      finish = resolve
      fail = reject
    })
    const timer = setTimeout(() => {
      if (this.pending?.id !== id) return
      this.pending = undefined
      fail(new Error('本机代理状态查询超时。'))
    }, 3500)
    this.pending = { id, request, finish, fail, timer }
    this.input.write(String(id) + '\n')
    return request
  }

  private receive(chunk: Buffer) {
    if (this.closed) return
    if (this.buffer.length + chunk.length > 2 * 1024 * 1024) {
      this.close('本机代理状态超过大小限制。')
      return
    }
    this.buffer = Buffer.concat([this.buffer, chunk])
    for (let newline = this.buffer.indexOf(10); newline !== -1; newline = this.buffer.indexOf(10)) {
      const line = this.buffer.subarray(0, newline)
      this.buffer = this.buffer.subarray(newline + 1)
      try {
        const frame = JSON.parse(line.toString('utf8'))
        if (!Number.isSafeInteger(frame?.id) || typeof frame.status?.connected !== 'boolean')
          throw new Error()
        if (frame.id !== this.pending?.id) continue
        const current = this.pending
        if (!current) continue
        clearTimeout(current.timer)
        this.pending = undefined
        current.finish(frame.status)
      } catch {
        this.close('本机代理返回无效状态。')
        return
      }
    }
  }

  close(reason = '本机代理状态通道已关闭。') {
    if (this.closed) return
    this.closed = true
    this.buffer = Buffer.alloc(0)
    if (this.pending) {
      clearTimeout(this.pending.timer)
      this.pending.fail(new Error(reason))
      this.pending = undefined
    }
    // 关闭专用通道后托管代理会退出，由正常退避机制负责恢复。
    this.input.end()
  }
}
