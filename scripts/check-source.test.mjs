import test from 'node:test'
import assert from 'node:assert/strict'
import { checkDocumentLinks, checkVersions, excluded } from './check-source.mjs'

test('document links use tracked paths even when an old asset still exists locally', () => {
  const files = ['README.md', 'docs/demo.md', 'docs/a b.mp4', 'internal/agent/main.go', 'LICENSE']
  const docs = {
    'README.md': '[demo](docs/demo.md#video) [code](internal/agent) [jump](#here) [web](https://example.com)',
    'docs/demo.md': '[license](../LICENSE) [video](a%20b.mp4)',
  }
  assert.equal(checkDocumentLinks(files, (name) => docs[name]), 4)
  docs['docs/demo.md'] = '![archived](old.png)'
  assert.throws(() => checkDocumentLinks(files, (name) => docs[name]), /docs\/old.png/)
})

test('rejects account files, exports, credentials and generated bundles', () => {
  for (const path of [
    'export/customer.qfb',
    'message.EML',
    'project/.env.local',
    'demo.env.key',
    'data/quotes.csv',
    'local/db.accounts.json',
    'local/foo.teams/t.json',
    'some/db.traces/test/run.jsonl',
    'workspace.json',
    'tmp/recording.mp4',
    'desktop/runtime/web/index.html',
    'web/dist/index.html',
    'release/desktop.zip',
    'output/preview.png',
    'promo/draft.mov',
    'report.sqlite3',
    'myapp.pfx',
  ])
    assert.equal(excluded(path), true, path)
})

test('permits source, templates and two synthetic messages', () => {
  for (const path of [
    '.env.example',
    'docs/sample-inquiry.eml',
    'docs/sample-reply.eml',
    'docs/Desktop.md',
    'web/src/Inbox.tsx',
    'internal/domain/order.go',
    'web/package-lock.json',
  ])
    assert.equal(excluded(path), false, path)
  assert.equal(excluded('docs/customer.eml'), true)
})

test('version drift in a lockfile or displayed version is caught', () => {
  const json = JSON.stringify({ version: '9.1.0', packages: { '': { version: '9.1.0' } } })
  const read = (path) =>
    path.endsWith('.json')
      ? json
      : 'const appVersion = "9.1.0"\nQuoteFlow 9.1.0 ·\nQuoteFlow.acceptance.9.1.0\'\n## v9.1.0 ·'
  assert.equal(checkVersions(read), '9.1.0')
  for (const which of ['web/package-lock.json', 'main.go', 'web/src/main.tsx', 'docs/Acceptance.html']) {
    assert.throws(() =>
      checkVersions((path) => (path === which ? read(path).replaceAll('9.1.0', '9.0.0') : read(path))),
    )
  }
})
