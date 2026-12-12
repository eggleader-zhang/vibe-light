import { mkdirSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { deflateSync } from 'node:zlib'

const output = resolve(dirname(process.argv[1]), '../resources/icons')
mkdirSync(output, { recursive: true })
const lights = [[251, 93, 84], [255, 191, 79], [99, 220, 150]]
const keys = ['red', 'yellow', 'green', 'gray']
const clamp = value => Math.max(0, Math.min(1, value))
const mix = (a, b, t) => a.map((v, i) => v + (b[i] - v) * clamp(t))

// 使用圆角矩形的有符号距离，边框和反光带在所有输出尺寸保持同心。
function box(x, y, halfWidth, halfHeight, radius) {
  const dx = Math.abs(x) - halfWidth + radius
  const dy = Math.abs(y) - halfHeight + radius
  return Math.hypot(Math.max(dx, 0), Math.max(dy, 0)) + Math.min(Math.max(dx, dy), 0) - radius
}

function sample(x, y, state) {
  const tray = state !== undefined
  const dy = y - 0.5
  const dx = x - 0.5
  let color
  if (!tray) {
    const tile = box(dx, dy, 0.462, 0.462, 0.106)
    if (tile > 0) return [0, 0, 0, 0]
    color = mix([59, 64, 70], [22, 25, 29], 0.23 * x + 0.77 * y)
    color = mix(color, [139, 145, 148], clamp(1 + tile / 0.0055) * (0.86 - y * 0.53))
    const shadow = box(dx, dy - 0.018, 0.382, 0.144, 0.144)
    color = mix(color, [8, 10, 13], 0.56 * Math.exp(-Math.max(0, shadow) * 40))
  }
  const capsule = box(dx, dy, tray ? 0.498 : 0.386, tray ? 0.251 : 0.149, tray ? 0.251 : 0.149)
  if (capsule > 0) return tray ? [0, 0, 0, 0] : [...color, 255]
  color = mix([21, 23, 27], [35, 39, 42], y)
  const rim = clamp(1 + capsule / (tray ? 0.040 : 0.008))
  color = mix(color, tray ? [122, 128, 134] : [116, 124, 130], rim * (dy < 0 ? 0.92 : 0.6))

  const radius = tray ? 0.102 : 0.082
  const spacing = tray ? 0.292 : 0.239
  const index = Math.max(0, Math.min(2, Math.round(dx / spacing) + 1))
  const lx = (dx - (index - 1) * spacing) / radius
  const ly = dy / radius
  const distance = Math.hypot(lx, ly)
  const lit = !tray || state === keys[index]
  const hue = state === 'gray' ? [112, 117, 124] : lights[index]
  if (distance > 1) {
    const glow = lit ? (tray ? 0.53 : 0.32) * Math.exp(-(distance - 1) * 3.4) : 0.035
    color = mix(color, hue, glow)
  } else {
    const lens = clamp(0.94 - ly * 0.21 - distance * distance * 0.22)
    color = lit ? mix(hue.map(v => v * 0.68), hue, lens) : mix([45, 47, 51], hue, state === 'gray' ? 0.42 : 0.23)
    if (lit) {
      const shine = Math.exp(-((lx + 0.29) ** 2 + (ly + 0.42) ** 2) * 3)
      color = mix(color, [255, 250, 227], shine * (tray ? 0.48 : 0.62))
    }
  }
  return [...color, 255]
}

const crcTable = Uint32Array.from({ length: 256 }, (_, index) => {
  let value = index
  for (let i = 0; i < 8; i++) value = (value & 1 ? 0xedb88320 : 0) ^ (value >>> 1)
  return value >>> 0
})
function chunk(name, data) {
  const bytes = Buffer.alloc(data.length + 12)
  bytes.writeUInt32BE(data.length)
  bytes.write(name, 4, 4, 'ascii')
  data.copy(bytes, 8)
  let crc = 0xffffffff
  for (const byte of bytes.subarray(4, -4)) crc = crcTable[(crc ^ byte) & 255] ^ (crc >>> 8)
  bytes.writeUInt32BE((crc ^ 0xffffffff) >>> 0, bytes.length - 4)
  return bytes
}

function png(size, state) {
  const stride = 1 + size * 4
  const pixels = Buffer.alloc(size * stride)
  for (let y = 0; y < size; y++) {
    const row = y * stride
    pixels[row] = 1
    let previous = [0, 0, 0, 0]
    for (let x = 0; x < size; x++) {
      const sums = [0, 0, 0]
      let alpha = 0
      // 每像素取十六个子样本，用预乘透明度求均值以消除轮廓黑边。
      for (let sy = 0; sy < 4; sy++) {
        for (let sx = 0; sx < 4; sx++) {
          const rgba = sample((x + (sx + 0.5) / 4) / size, (y + (sy + 0.5) / 4) / size, state)
          alpha += rgba[3]
          for (let c = 0; c < 3; c++) sums[c] += rgba[c] * rgba[3]
        }
      }
      const current = [...sums.map(sum => alpha ? Math.round(sum / alpha) : 0), Math.round(alpha / 16)]
      for (let c = 0; c < 4; c++) pixels[row + 1 + x * 4 + c] = (current[c] - previous[c]) & 255
      previous = current
    }
  }
  const header = Buffer.alloc(13)
  header.writeUInt32BE(size, 0)
  header.writeUInt32BE(size, 4)
  header[8] = 8
  header[9] = 6
  return Buffer.concat([Buffer.from('89504e470d0a1a0a', 'hex'), chunk('IHDR', header),
    chunk('IDAT', deflateSync(pixels, { level: 9 })), chunk('IEND', Buffer.alloc(0))])
}

writeFileSync(join(output, 'icon.png'), png(512))
const sizes = [16, 32, 48, 64, 128, 256]
const frames = sizes.map(size => png(size))
const directory = Buffer.alloc(6 + sizes.length * 16)
directory.writeUInt16LE(1, 2)
directory.writeUInt16LE(sizes.length, 4)
let offset = directory.length
frames.forEach((frame, index) => {
  const entry = 6 + index * 16
  directory[entry] = directory[entry + 1] = sizes[index] % 256
  directory.writeUInt16LE(1, entry + 4)
  directory.writeUInt16LE(32, entry + 6)
  directory.writeUInt32LE(frame.length, entry + 8)
  directory.writeUInt32LE(offset, entry + 12)
  offset += frame.length
})
writeFileSync(join(output, 'icon.ico'), Buffer.concat([directory, ...frames]))
for (const key of keys) {
  writeFileSync(join(output, 'tray-' + key + '.png'), png(16, key))
  writeFileSync(join(output, 'tray-' + key + '@2x.png'), png(32, key))
}
console.info('已生成应用图标、六帧 Windows 图标和八个托盘图标。')
