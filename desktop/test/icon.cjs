const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const { readFileSync } = require('node:fs')
const { join } = require('node:path')
const test = require('node:test')
const { crc32, inflateSync } = require('node:zlib')

test('the two shipped marks are reproducible from the geometric source', () => {
  execFileSync(process.execPath, [join(__dirname, '../icon.cjs'), '--check'])
})

test('all ICO entries decode to 32-bit RGBA with transparent corners', () => {
  const ico = readFileSync(join(__dirname, '../assets/quoteflow.ico'))
  const sizes = [16, 20, 24, 28, 32, 40, 48, 64, 96, 128, 256]
  assert.equal(ico.readUInt32LE(), 0x00010000)
  assert.equal(ico.readUInt16LE(4), sizes.length)
  let next = 6 + 16 * sizes.length
  for (const [index, size] of sizes.entries()) {
    const pos = 6 + 16 * index
    assert.equal(ico[pos] || 256, size)
    assert.equal(ico[pos + 1] || 256, size)
    assert.equal(ico.readUInt16LE(pos + 6), 32)
    assert.equal(ico.readUInt32LE(pos + 12), next)
    const start = next
    next += ico.readUInt32LE(pos + 8)
    const png = ico.subarray(start, next)
    assert.equal(png.subarray(0, 8).toString('hex'), '89504e470d0a1a0a')
    assert.equal(png.readUInt32BE(16), size)
    assert.equal(png.readUInt32BE(20), size)
    assert.equal(png.readUInt16BE(24), 0x0806)
    const chunks = []
    for (let offset = 8; offset < png.length;) {
      const end = offset + 8 + png.readUInt32BE(offset)
      assert.equal(crc32(png.subarray(offset + 4, end)), png.readUInt32BE(end))
      if (png.toString('ascii', offset + 4, offset + 8) === 'IDAT') chunks.push(png.subarray(offset + 8, end))
      offset = end + 4
    }
    const stride = 1 + size * 4
    const pixels = inflateSync(Buffer.concat(chunks))
    assert.equal(pixels.length, stride * size)
    for (let start = 0; start < pixels.length; start += stride) {
      assert.equal(pixels[start], 1)
      for (let i = start + 5; i < start + stride; i++) pixels[i] += pixels[i - 4]
    }
    assert.equal(pixels[4], 0)
    assert.equal(pixels.at(-1), 0)
    assert.equal(pixels.readUInt32BE(1 + 2 * size), 0x1742beff)
    assert.equal(pixels.readUInt32BE(1 + 2 * size + Math.floor(size * 0.22) * stride), 0xffffffff)
    assert.equal(pixels.readUInt32BE(1 + 2 * size + (size / 2) * stride), 0x9be1ffff)
  }
  assert.equal(next, ico.length)
})
