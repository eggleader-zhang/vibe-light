import { redactLog } from '../shared/helpers.ts'
import type { LogEntry, LogSource } from '../shared/types.ts'

export class LogBuffer {
  private entries: LogEntry[] = []
  private sequence = 0
  onChange: () => void = () => {}

  add(source: LogSource, text: string) {
    for (const line of redactLog(text).split(/\r?\n/)) {
      if (!line.trim()) continue
      this.entries.push({ id: ++this.sequence, at: new Date().toISOString(), source, text: line.slice(0, 4096) })
    }
    if (this.entries.length > 300) this.entries.splice(0, this.entries.length - 300)
    this.onChange()
  }

  list() { return this.entries.slice() }
  clear() { this.entries = []; this.onChange() }
  format() { return this.entries.map(line => `${line.at} [${line.source}] ${line.text}`).join('\n') }
}
