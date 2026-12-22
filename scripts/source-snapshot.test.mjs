import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { crc32 } from 'node:zlib'
import { committedFiles, inspect, validateFile, zip } from './source-snapshot.mjs'

test('reject private, ambiguous, traversal and unreviewed asset paths', () => {
  for (const name of [
    '.git/HEAD.md',
    'logs/client.txt',
    'd/../agent.go',
    'a//b.json',
    'a\\b.go',
    'NUL.txt',
    'data/a.md',
    '.env',
    'docs/import.eml',
    'private/qf.pdf',
    'docs/old.png',
  ]) {
    assert.throws(() => validateFile(name, Buffer.from('sample')), undefined, name)
  }
  assert.throws(
    () =>
      inspect(
        new Map([
          ['a.md', Buffer.alloc(0)],
          ['A.md', Buffer.alloc(0)],
        ])
      ),
    /Duplicate/
  )
})

test('reject renamed or replaced media and samples, including an old textual SVG', () => {
  const logo = readFileSync(new URL('../web/public/logo.svg', import.meta.url), 'utf8')
  validateFile('web/public/logo.svg', Buffer.from(logo.replace(/\r?\n/g, '\r\n')))
  assert.throws(() => validateFile('web/public/logo.svg', Buffer.from('<svg/>')), /changed asset/)
  assert.throws(() => validateFile('docs/sample-inquiry.eml', Buffer.from('other')), /changed asset/)
  assert.throws(() => validateFile('docs/logo.txt', Buffer.from(logo)), /Unexpected media/)
  assert.throws(() => validateFile('docs/renamed.md', Buffer.from([137, 80, 78, 71, 0])), /Unapproved/)
  assert.throws(() => validateFile('docs/test.md', Buffer.from('API_KEY=' + 'u'.repeat(32))), /sensitive/)
})

test('ZIP has stable UTF-8 paths and CRC, fixed timestamps, no host or Git metadata', () => {
  const contents = Buffer.from('测试')
  const files = new Map([
    ['问题.md', contents],
    ['LICENSE', Buffer.from('example')],
  ])
  const bytes = zip(files)
  assert.deepEqual(bytes, zip(new Map([...files].reverse())))
  const end = bytes.length - 22
  assert.equal(bytes.readUInt32LE(end), 0x06054b50)
  assert.equal(bytes.readUInt16LE(end + 10), files.size)
  assert.equal(bytes.readUInt16LE(end + 20), 0)
  let offset = 0
  for (const key of ['LICENSE', '问题.md']) {
    assert.equal(bytes.readUInt32LE(offset), 0x04034b50)
    assert.equal(bytes.readUInt16LE(offset + 6), 0x800)
    assert.equal(bytes.readUInt16LE(offset + 10), 0)
    assert.equal(bytes.readUInt16LE(offset + 12), 33)
    assert.equal(bytes.readUInt32LE(offset + 14), crc32(files.get(key)))
    assert.equal(bytes.readUInt16LE(offset + 28), 0)
    const start = offset + 30 + bytes.readUInt16LE(offset + 26)
    assert.equal(bytes.toString('utf8', offset + 30, start), 'QuoteFlow/' + key)
    offset = start + bytes.readUInt32LE(offset + 18)
    assert.deepEqual(bytes.subarray(start, offset), files.get(key))
  }
  assert.equal(offset, bytes.readUInt32LE(end + 16))
  assert.equal(bytes.readUInt32LE(offset), 0x02014b50)
})

test('only Git blobs are read, never the archive directory or .git internals', () => {
  const files = committedFiles(new URL('../', import.meta.url))
  assert(files.has('LICENSE'))
  assert(![...files.keys()].some((p) => /^(?:\.git|release|\.tools)\//.test(p)))
})
