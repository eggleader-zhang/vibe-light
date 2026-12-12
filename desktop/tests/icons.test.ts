import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import { inflateSync } from 'node:zlib'

const directory = join(process.cwd(), 'resources', 'icons')
function verifyPNG(data: Buffer, size: number) {
  assert.equal(data.subarray(0, 8).toString('hex'), '89504e470d0a1a0a')
  assert.equal(data.readUInt32BE(16), size)
  assert.equal(data.readUInt32BE(20), size)
  const parts = []
  for (let offset = 8; offset < data.length;) {
    const length = data.readUInt32BE(offset)
    if (data.toString('ascii', offset + 4, offset + 8) === 'IDAT') parts.push(data.subarray(offset + 8, offset + 8 + length))
    offset += length + 12
  }
  assert.equal(inflateSync(Buffer.concat(parts)).length, (size * 4 + 1) * size)
}
test('应用图标与两档托盘图标均可解码，四种灯态各不相同', () => {
  verifyPNG(readFileSync(join(directory, 'icon.png')), 512)
  for (const [suffix, size] of [['', 16], ['@2x', 32]] as const) {
    const images = new Set<string>()
    for (const key of ['red', 'yellow', 'green', 'gray']) {
      const png = readFileSync(join(directory, 'tray-' + key + suffix + '.png'))
      verifyPNG(png, size)
      images.add(png.toString('base64'))
    }
    assert.equal(images.size, 4)
  }
})
test('Windows 图标目录逐项指向完整的六种 PNG 帧', () => {
  const file = readFileSync(join(directory, 'icon.ico'))
  assert.equal(file.readUInt16LE(2), 1)
  assert.equal(file.readUInt16LE(4), 6)
  for (const [index, size] of [16, 32, 48, 64, 128, 256].entries()) {
    const entry = 6 + index * 16
    const length = file.readUInt32LE(entry + 8), offset = file.readUInt32LE(entry + 12)
    assert.equal(file[entry] || 256, size)
    assert.ok(offset + length <= file.length)
    verifyPNG(file.subarray(offset, offset + length), size)
  }
})
