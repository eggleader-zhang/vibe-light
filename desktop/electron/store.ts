import { mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import type { Preferences } from '../shared/types.ts'
import { normalizeMirrorUrl } from '../shared/update.ts'

function preferences(value: Partial<Preferences> | null, releaseTag = ''): Preferences {
  let updateMirrorUrl = ''
  if (typeof value?.updateMirrorUrl === 'string') {
    try { updateMirrorUrl = normalizeMirrorUrl(value.updateMirrorUrl) }
    catch { /* 忽略损坏的镜像配置，保留其他偏好。 */ }
  }
  return {
    updateSource: value?.updateSource === 'mirror' ? 'mirror' : 'github',
    updateMirrorUrl,
    includePrerelease: typeof value?.includePrerelease === 'boolean' ? value.includePrerelease : releaseTag.startsWith('main-'),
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
  private previewChosen = false
  constructor(directory: string, warn: (message: string) => void, releaseTag = '') {
    this.file = join(directory, 'ui-prefs.json')
    this.value = preferences(null, releaseTag)
    try {
      const saved = JSON.parse(readFileSync(this.file, 'utf8'))
      this.previewChosen = typeof saved?.includePrerelease === 'boolean'
      this.value = preferences(saved, releaseTag)
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== 'ENOENT') warn('界面偏好读取失败，已使用默认值。')
    }
  }

  update(patch: Partial<Preferences>) {
    const next = preferences({ ...this.value, ...patch })
    // 暂停上报等无关操作不应固定预览版策略，直到用户保存更新设置。
    const previewChosen = this.previewChosen || typeof patch.includePrerelease === 'boolean'
    const saved = previewChosen ? next : { ...next, includePrerelease: undefined }
    const temporary = this.file + '.tmp.' + process.pid
    mkdirSync(dirname(this.file), { recursive: true })
    try {
      writeFileSync(temporary, JSON.stringify(saved, null, 2) + '\n', { mode: 0o600 })
      renameSync(temporary, this.file)
      this.previewChosen = previewChosen
      this.value = next
    } finally {
      rmSync(temporary, { force: true })
    }
    return next
  }
}
