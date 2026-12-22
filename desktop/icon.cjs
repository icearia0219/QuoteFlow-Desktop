// The five geometric layers below are the source of both QuoteFlow marks.
// Run with Node 24. No browser, system fonts or image libraries are involved.
const fs = require('node:fs')
const path = require('node:path')
const { constants, crc32, deflateSync } = require('node:zlib')

const side = 64
const sizes = [16, 20, 24, 28, 32, 40, 48, 64, 96, 128, 256]
const blue = '#1742be'
const layers = [
  square(0, 64, 17, blue),
  square(11, 40, 14, '#ffffff'),
  square(19, 24, 6, blue),
  ribbon(22, 15, blue),
  ribbon(26, 11, '#9be1ff'),
]
const svg = [
  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${side} ${side}">`,
  ...layers.map((layer) => '  ' + layer.svg),
  '</svg>',
  '',
].join('\n')

function square(start, width, radius, fill) {
  const center = start + width / 2
  const inner = width / 2 - radius
  return {
    svg: `<rect x="${start}" y="${start}" width="${width}" height="${width}" rx="${radius}" fill="${fill}"/>`,
    rgb: Buffer.from(fill.slice(1), 'hex'),
    contains(x, y) {
      const dx = Math.max(0, Math.abs(x - center) - inner)
      const dy = Math.max(0, Math.abs(y - center) - inner)
      return dx * dx + dy * dy <= radius * radius
    },
  }
}

function ribbon(start, width, fill) {
  return {
    svg: `<path d="M${start} 30h${width}l21 21H${start + 21}Z" fill="${fill}"/>`,
    rgb: Buffer.from(fill.slice(1), 'hex'),
    contains(x, y) {
      const offset = x - start - (y - 30)
      return y >= 30 && y < 51 && offset >= 0 && offset < width
    },
  }
}

// Sample at subpixel centers. Only covered samples contribute to straight RGB.
// Filtering each row against the previous pixel keeps the flat fills compact.
function rows(size) {
  const samples = 8
  const step = side / (size * samples)
  const stride = 1 + size * 4
  const raw = Buffer.alloc(size * stride)
  for (let y = 0; y < size; y++) {
    const start = y * stride
    raw[start] = 1 // PNG Sub
    for (let x = 0; x < size; x++) {
      let r = 0,
        g = 0,
        b = 0,
        covered = 0
      for (let j = 0; j < samples; j++) {
        for (let i = 0; i < samples; i++) {
          const sx = (x * samples + i + 0.5) * step
          const sy = (y * samples + j + 0.5) * step
          for (let k = layers.length - 1; k >= 0; k--) {
            const layer = layers[k]
            if (!layer.contains(sx, sy)) continue
            r += layer.rgb[0]
            g += layer.rgb[1]
            b += layer.rgb[2]
            covered++
            break
          }
        }
      }
      if (!covered) continue
      const pos = start + 1 + x * 4
      raw[pos] = Math.round(r / covered)
      raw[pos + 1] = Math.round(g / covered)
      raw[pos + 2] = Math.round(b / covered)
      raw[pos + 3] = Math.round((covered * 255) / (samples * samples))
    }
    for (let i = start + stride - 1; i >= start + 5; i--) raw[i] -= raw[i - 4]
  }
  return raw
}

function chunk(type, data) {
  const buf = Buffer.alloc(12 + data.length)
  buf.writeUInt32BE(data.length)
  buf.write(type, 4, 'ascii')
  data.copy(buf, 8)
  buf.writeUInt32BE(crc32(buf.subarray(4, -4)), buf.length - 4)
  return buf
}

function png(size) {
  const header = Buffer.alloc(13)
  header.writeUInt32BE(size)
  header.writeUInt32BE(size, 4)
  header[8] = 8
  header[9] = 6 // RGBA
  return Buffer.concat([
    Buffer.from('89504e470d0a1a0a', 'hex'),
    chunk('IHDR', header),
    chunk('IDAT', deflateSync(rows(size), { strategy: constants.Z_RLE })),
    chunk('IEND', Buffer.alloc(0)),
  ])
}

function ico() {
  const head = Buffer.alloc(6 + sizes.length * 16)
  head.writeUInt16LE(1, 2)
  head.writeUInt16LE(sizes.length, 4)
  let offset = head.length
  const images = sizes.map((size, i) => {
    const image = png(size)
    const pos = 6 + i * 16
    head[pos] = head[pos + 1] = size % 256 // 256 is encoded as zero.
    head.writeUInt16LE(1, pos + 4)
    head.writeUInt16LE(32, pos + 6)
    head.writeUInt32LE(image.length, pos + 8)
    head.writeUInt32LE(offset, pos + 12)
    offset += image.length
    return image
  })
  return Buffer.concat([head, ...images])
}

if (require.main === module) {
  const args = process.argv.slice(2)
  if (args.length && (args.length !== 1 || args[0] !== '--check'))
    throw Error('Usage: node desktop/icon.cjs [--check]')
  const web = path.join(__dirname, '../web/public/logo.svg')
  const win = path.join(__dirname, 'assets/quoteflow.ico')
  const icon = ico()
  if (args[0] === '--check') {
    if (fs.readFileSync(web, 'utf8').replaceAll('\r\n', '\n') !== svg || !fs.readFileSync(win).equals(icon)) {
      throw Error('Stale QuoteFlow icons. Run node desktop/icon.cjs')
    }
    console.log('Verified QuoteFlow SVG and ICO (' + sizes.length + ' sizes)')
  } else {
    fs.writeFileSync(web, svg)
    fs.writeFileSync(win, icon)
  }
}
