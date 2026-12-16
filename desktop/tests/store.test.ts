import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import { LogBuffer } from '../electron/logs.ts'
import { PreferenceStore } from '../electron/store.ts'

test('旧偏好中的废弃字段会被忽略，重新保存后仅保留允许字段', t => {
  const work = join(process.cwd(), '.work')
  mkdirSync(work, { recursive: true })
  const directory = mkdtempSync(join(work, 'prefs-'))
  t.after(() => rmSync(directory, { recursive: true, force: true }))
  const file = join(directory, 'ui-prefs.json')
  writeFileSync(file, JSON.stringify({ token: 'fixture-secret', paused: true, legacyRemovedKey: ['Stop', 9], unknownFlag: true }))
  const store = new PreferenceStore(directory, assert.fail)
  assert.ok(!('legacyRemovedKey' in store.value) && !('unknownFlag' in store.value))
  store.update({ onboardingCompleted: true })
  assert.doesNotMatch(readFileSync(file, 'utf8'), /token|legacyRemovedKey|unknownFlag/)
  assert.deepEqual(new PreferenceStore(directory, assert.fail).value, store.value)
  assert.equal(store.value.paused, true)
})
test('两种代理流与应用日志共用 300 行缓存，复制前已脱敏', () => {
  const logs = new LogBuffer()
  for (let i = 0; i < 310; i++) logs.add('应用', '记录 ' + i)
  logs.add('代理输出', 'Bearer secret-output\n第二行')
  logs.add('代理错误', '{"token":"secret-error"}')
  const entries = logs.list()
  assert.equal(entries.length, 300)
  assert.equal(entries[0].text, '记录 13')
  assert.ok(Number.isFinite(Date.parse(entries[0].at)))
  assert.doesNotMatch(logs.format(), /secret-/)
  assert.match(logs.format(), /\[代理错误\]/)
  logs.clear()
  assert.deepEqual(logs.list(), [])
})

test('旧偏好按发布标签选择预览版默认值，显式设置跨版本保留', t => {
  const work = join(process.cwd(), '.work')
  mkdirSync(work, { recursive: true })
  const directory = mkdtempSync(join(work, 'update-prefs-'))
  t.after(() => rmSync(directory, { recursive: true, force: true }))
  const file = join(directory, 'ui-prefs.json')
  writeFileSync(file, JSON.stringify({ paused: true, updateSource: '其他', updateMirrorUrl: 'file:///tmp' }))
  const stable = new PreferenceStore(directory, assert.fail, 'v1.1.0')
  assert.equal(stable.value.includePrerelease, false)
  stable.update({ onboardingCompleted: true })
  const tag = 'main-20261214-c278fc7'
  const store = new PreferenceStore(directory, assert.fail, tag)
  assert.equal(store.value.updateSource, 'github')
  assert.equal(store.value.updateMirrorUrl, '')
  assert.equal(store.value.includePrerelease, true)
  store.update({ includePrerelease: false, updateSource: 'mirror', updateMirrorUrl: 'https://mirror.test' })
  const saved = new PreferenceStore(directory, assert.fail, tag)
  assert.equal(saved.value.includePrerelease, false)
  assert.equal(saved.value.updateSource, 'mirror')
  assert.equal(saved.value.updateMirrorUrl, 'https://mirror.test/')
  assert.equal(saved.value.paused, true)
  saved.update({ includePrerelease: true })
  assert.equal(new PreferenceStore(directory, assert.fail, 'v1.2.0').value.includePrerelease, true)
})
