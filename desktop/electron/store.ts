import { mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import type { Preferences } from '../shared/types.ts'

function preferences(value: Partial<Preferences> | null): Preferences {
  return {
    zcodeConfigPath: typeof value?.zcodeConfigPath === 'string' ? value.zcodeConfigPath : '',
    zcodeCheckedEvents: Array.isArray(value?.zcodeCheckedEvents)
      ? [...new Set(value.zcodeCheckedEvents.filter((item): item is string => typeof item === 'string'))] : [],
    paused: value?.paused === true,
    onboardingCompleted: value?.onboardingCompleted === true,
  }
}

export class PreferenceStore {
  readonly file: string
  value: Preferences
  constructor(directory: string, warn: (message: string) => void) {
    this.file = join(directory, 'ui-prefs.json')
    this.value = preferences(null)
    try {
      this.value = preferences(JSON.parse(readFileSync(this.file, 'utf8')))
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== 'ENOENT') warn('界面偏好读取失败，已使用默认值。')
    }
  }

  update(patch: Partial<Preferences>) {
    const next = preferences({ ...this.value, ...patch })
    const temporary = this.file + '.tmp.' + process.pid
    mkdirSync(dirname(this.file), { recursive: true })
    try {
      writeFileSync(temporary, JSON.stringify(next, null, 2) + '\n', { mode: 0o600 })
      renameSync(temporary, this.file)
      this.value = next
    } finally {
      rmSync(temporary, { force: true })
    }
    return next
  }
}
