import assert from 'node:assert/strict'
import { PassThrough } from 'node:stream'
import { test } from 'node:test'
import { StatusPipe } from '../electron/status-pipe.ts'

test('托管状态通道合并并发查询，忽略旧序号，支持中文响应分片', async t => {
  const input = new PassThrough(), output = new PassThrough()
  const pipe = new StatusPipe(input, output)
  t.after(() => pipe.close())
  const first = pipe.read()
  assert.equal(pipe.read(), first)
  assert.equal(input.read().toString(), '1\n')
  const row = Buffer.from('{"id":1,"status":{"connected":true,"deviceName":"测试机"}}\n')
  output.write(row.subarray(0, row.length - 8))
  output.write(row.subarray(row.length - 8))
  assert.equal((await first).deviceName, '测试机')
  const fresh = pipe.read()
  assert.equal(input.read().toString(), '2\n')
  output.write(Buffer.concat([row, Buffer.from('{"id":2,"status":{"connected":false}}\n')]))
  assert.equal((await fresh).connected, false)
  const pending = pipe.read()
  pipe.close()
  await assert.rejects(pending, /已关闭/)
})

test('异常帧不会进入状态、错误或日志', async () => {
  for (const chunk of [Buffer.from('invalid-private-value\n'), Buffer.alloc(2 * 1024 * 1024 + 1)]) {
    const input = new PassThrough(), output = new PassThrough()
    const pipe = new StatusPipe(input, output)
    const pending = pipe.read()
    output.write(chunk)
    await assert.rejects(pending, (err: Error) => {
      assert.doesNotMatch(err.message, /private-value/)
      return true
    })
    await assert.rejects(pipe.read(), /已关闭/)
  }
})
