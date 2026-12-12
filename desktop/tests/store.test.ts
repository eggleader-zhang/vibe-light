import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import { LogBuffer } from '../electron/logs.ts'
import { PreferenceStore } from '../electron/store.ts'

test('偏好写入仅保留允许字段，重新打开可恢复暂停状态和已勾选事件', t => {
  const work = join(process.cwd(), '.work')
  mkdirSync(work, { recursive: true })
  const directory = mkdtempSync(join(work, 'prefs-'))
  t.after(() => rmSync(directory, { recursive: true, force: true }))
  const file = join(directory, 'ui-prefs.json')
  writeFileSync(file, JSON.stringify({ token: 'fixture-secret', paused: true, zcodeCheckedEvents: ['Stop', 9, 'Stop'] }))
  const store = new PreferenceStore(directory, assert.fail)
  assert.deepEqual(store.value.zcodeCheckedEvents, ['Stop'])
  store.update({ zcodeConfigPath: '/config.json', onboardingCompleted: true })
  assert.ok(!readFileSync(file, 'utf8').includes('token'))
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
