// Build one reproducible, history-free distribution from committed Git blobs.
import { isUtf8 } from 'node:buffer'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { existsSync, lstatSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { crc32 } from 'node:zlib'
import { checkDocumentLinks, checkVersions, excluded } from './check-source.mjs'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const digest = (bytes) => createHash('sha256').update(bytes).digest('hex')

// Require both the reviewed path and its content. Changes need an explicit
// review, including replacements of the workbook or a sample mail message.
const pins = new Map(
  Object.entries({
    'desktop/assets/quoteflow.ico': '0973b3485f334e75ce5702becfc854943f08c8c7a0d112be0c5dc425582585c4',
    'web/public/logo.svg': '469d96333bc0194f1345cf6e2911a36f9954f2f8001c90c15869084d665dca05',
    'docs/示例报价单.xlsx': '6bc523b21b9f56ccacc291f6b3c4cb8b561c3481d2b56e6ebe0d67b9110f9c95',
    'docs/Inbox-0.34.png': '2184d07aae1443d1362227af27c39bde2c51b2c1c62b4b5818659e0e46676fd2',
    'docs/Revision-0.34.png': 'bc525388afbd0e74f88b6eb2e116e910526d5b10ce519c7e7cc8797ea720f2b4',
    'docs/Order-0.34.png': '4487cd1b779c5b865aedabb0c08a6ca92c01dd343f2e22b32624cc34076967f9',
    'docs/QuoteFlow-demo-0.34.mp4': '258ab2732e9bde2dfc5944edd4b110b4ab37ead41190ebac5d18640ff425ecf6',
    'docs/QuoteFlow-workspace.png': 'c86391b7b79f27b2286d84ed9c0d26b272eb3d01acda2ce2f0b37e978f14ab38',
    'docs/QuoteFlow-agent.gif': 'f238e9e9b5c8b90ad8fe501f0452bdfd1a88c3e0b70bf572f32e34c31d62a2d6',
    'docs/sample-inquiry.eml': 'd74fbb9a07a64bb246660582f023b28689985c990e107b4942122874b089a7c2',
    'docs/sample-reply.eml': 'c0e770271a070891377f6f783b277d9a6ddbe8b26b9eb2d0f4698d6e0b33a1ab',
    '.env.example': 'e571cd3302aab4d6ec4de5920a13ba53c082a878c495f60446521d3176637d3f',
  })
)

const textFile =
  /^(?:Dockerfile|LICENSE|\.gitignore|\.dockerignore)$|\.(?:md|txt|yml|yaml|go|mod|sum|js|mjs|cjs|json|ts|tsx|html|css|ps1|cmd)$/
const badPart = /[\\:*?"<>|\x00-\x1f]|[. ]$|^\.git$|^(?:con|prn|aux|nul|com\d|lpt\d)(?:\.|$)/i
const credential =
  /-----BEGIN (?:EC |RSA |OPENSSH |DSA |ENCRYPTED )?PRIVATE KEY-----|\b(?:gh[pousr]_[\w]{30,}|github_pat_[\w]{50,}|sk-(?:proj-|ant-)?[\w-]{30,})\b|(?:API_KEY|MAIL_PASSWORD|APP_SECRET)\s*=\s*['"]?[\w-]{20,}/
const personalPath =
  /\b[a-z]:[\\/]+(?:users|xwechat_files|feishu_download)[\\/]+[\p{L}\p{N}_-]+|wxid_[a-z0-9]{5,}/iu

export function validateFile(name, bytes) {
  if (excluded(name) || name.split('/').some((p) => !p || badPart.test(p)))
    throw Error('Private or unsafe path: ' + name)
  if (pins.has(name)) {
    const value = /\.(?:svg|eml|example)$/.test(name) ? bytes.toString('utf8').replace(/\r\n/g, '\n') : bytes
    if (digest(value) !== pins.get(name)) throw Error('Review changed asset: ' + name)
    return
  }
  if (!textFile.test(name) || !isUtf8(bytes) || bytes.includes(0)) throw Error('Unapproved file: ' + name)
  const s = bytes.toString('utf8')
  if (credential.test(s) || personalPath.test(s)) throw Error('Review sensitive content: ' + name)
  if (
    /^\s*(?:<\?xml[^>]*>\s*)?<svg\b|^%PDF-|data:(?:image|video)\/[\w+.-]+;base64,[a-z0-9+/=]{100,}/i.test(s)
  ) {
    throw Error('Unexpected media: ' + name)
  }
}

export function inspect(files) {
  const seen = new Set()
  for (const [name, bytes] of files) {
    const key = name.normalize('NFC').toLowerCase()
    if (seen.has(key)) throw Error('Duplicate archive path: ' + name)
    seen.add(key)
    validateFile(name, bytes)
  }
  for (const name of [...pins.keys(), 'LICENSE', 'README.md', 'README.en.md', 'docs/ThirdPartyNotices.txt']) {
    if (!files.has(name)) throw Error('Missing distribution file: ' + name)
  }
  const read = (name) => files.get(name).toString('utf8')
  const version = checkVersions(read)
  const links = checkDocumentLinks([...files.keys()], (name) =>
    read(name).replace(/<(?:img|a)\s[^>]*?(?:src|href)="([^"]+)"[^>]*>/gi, '[]($1)')
  )
  return { version, links }
}

export function committedFiles(dir) {
  const maxBuffer = 96 * 1024 * 1024
  const git = (args, input) =>
    execFileSync('git', ['--no-replace-objects', ...args], { cwd: dir, input, maxBuffer })
  const commit = git(['rev-parse', '--verify', 'HEAD^{commit}']).toString().trim()
  const tree = git(['ls-tree', '-r', '-z', '--full-tree', commit])
  if (!isUtf8(tree)) throw Error('Expected UTF-8 paths')
  const entries = tree
    .toString()
    .split('\0')
    .filter(Boolean)
    .map((entry) => {
      const match = /^(100644|100755) blob ([a-f0-9]+)\t([^\n\t]+)$/.exec(entry)
      if (!match) throw Error('Expected regular files only, no symbolic links or submodules')
      return { oid: match[2], name: match[3] }
    })
  // Read raw blobs without checkout filters, local newlines, or archive attributes.
  const data = git(['cat-file', '--batch'], entries.map((e) => e.oid + '\n').join(''))
  const files = new Map()
  let offset = 0
  for (const { oid, name } of entries) {
    const split = data.indexOf(10, offset)
    const [id, type, size] = data.toString('ascii', offset, split).split(' ')
    const end = split + 1 + Number(size)
    if (id !== oid || type !== 'blob' || data[end] !== 10) throw Error('Unreadable Git blob')
    files.set(name, data.subarray(split + 1, end))
    offset = end + 1
  }
  return files
}

// ZIP32, stored entries in stable order, fixed DOS epoch (1980-01-01),
// UTF-8 names, no timestamps from the host, extra fields or commit comments.
export function zip(files) {
  const records = [],
    directory = []
  let offset = 0
  for (const name of [...files.keys()].sort()) {
    const filename = Buffer.from('QuoteFlow/' + name)
    const bytes = files.get(name)
    const header = Buffer.alloc(30)
    header.writeUInt32LE(0x04034b50)
    header.writeUInt16LE(20, 4)
    header.writeUInt16LE(0x800, 6)
    header.writeUInt16LE(33, 12)
    header.writeUInt32LE(crc32(bytes), 14)
    header.writeUInt32LE(bytes.length, 18)
    header.writeUInt32LE(bytes.length, 22)
    header.writeUInt16LE(filename.length, 26)
    records.push(header, filename, bytes)
    const index = Buffer.alloc(46)
    index.writeUInt32LE(0x02014b50)
    index.writeUInt16LE(20, 4)
    header.copy(index, 6, 4)
    index.writeUInt32LE(offset, 42)
    directory.push(index, filename)
    offset += header.length + filename.length + bytes.length
  }
  const central = Buffer.concat(directory)
  const end = Buffer.alloc(22)
  end.writeUInt32LE(0x06054b50)
  end.writeUInt16LE(files.size, 8)
  end.writeUInt16LE(files.size, 10)
  end.writeUInt32LE(central.length, 12)
  end.writeUInt32LE(offset, 16)
  return Buffer.concat([...records, central, end])
}

function main(args) {
  if (args.length && (args.length !== 1 || args[0] !== '--check'))
    throw Error('Usage: node scripts/source-snapshot.mjs [--check]')
  const files = committedFiles(root)
  const { version, links } = inspect(files)
  const archive = zip(files)
  const name = 'QuoteFlow-Source-' + version + '.zip'
  const checksum = digest(archive) + '  ' + name
  const output = join(root, 'release')
  if (!args.length) mkdirSync(output, { recursive: true })
  if (!lstatSync(output).isDirectory()) throw Error('Use a regular release directory')
  for (const [file, expected] of [
    [name, archive],
    [name + '.sha256', Buffer.from(checksum + '\n')],
  ]) {
    const target = join(output, file)
    if (!args.length && !existsSync(target)) writeFileSync(target, expected, { flag: 'wx' })
    if (!lstatSync(target).isFile() || !readFileSync(target).equals(expected))
      throw Error('Snapshot mismatch: ' + file)
  }
  console.log('Verified', files.size, 'committed files and', links, 'links')
  console.log(checksum)
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    main(process.argv.slice(2))
  } catch (error) {
    console.error(error.message)
    process.exitCode = 1
  }
}
