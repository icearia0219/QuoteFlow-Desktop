// Read the Git index, including staged edits. Never load a local workspace
// or .env file. This check covers paths and release metadata, not ownership
// or the contents of arbitrary media and credentials.
import { execFileSync } from 'node:child_process'
import { dirname, posix, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const samples = new Set(['docs/sample-inquiry.eml', 'docs/sample-reply.eml', '.env.example'])
const directory =
  /(^|\/)(data|workspace|logs|node_modules|\.tools|release|tmp|promo|output|test-results|验证记录|[^/]+\.(?:teams|traces))\//i
const sensitive =
  /(^|\/)(?:\.env[^/]*|workspace\.json|business\.json|[^/]*\.accounts\.json)$|\.(?:qfb|eml|log|jsonl|db|sqlite3?|pem|key|pfx|p12|exe|asar)$/i

export function excluded(path) {
  if (samples.has(path)) return false
  return (
    directory.test(path) ||
    sensitive.test(path) ||
    /^(?:desktop\/(?:runtime|dist|out|build)|web\/dist)\//i.test(path)
  )
}

export function checkVersions(read) {
  const version = JSON.parse(read('desktop/package.json')).version
  if (!/^\d+\.\d+\.\d+$/.test(version)) throw Error('Invalid desktop version')
  for (const folder of ['desktop', 'web']) {
    const manifest = JSON.parse(read(folder + '/package.json'))
    const lock = JSON.parse(read(folder + '/package-lock.json'))
    if ([manifest.version, lock.version, lock.packages[''].version].some((v) => v !== version)) {
      throw Error(folder + ' and its lockfile must match ' + version)
    }
  }
  const markers = {
    'main.go': 'const appVersion = "' + version + '"',
    'web/src/main.tsx': 'QuoteFlow ' + version + ' ',
    'docs/Acceptance.html': 'QuoteFlow.acceptance.' + version + "'",
    'CHANGELOG.md': '## v' + version + ' ·',
  }
  for (const [path, marker] of Object.entries(markers)) {
    if (!read(path).includes(marker)) throw Error('Version mismatch in ' + path)
  }
  return version
}

// Inspect the index, so a local-only video or an archived mockup cannot hide a
// broken link on GitHub. This covers inline Markdown links, not URLs or anchors.
export function checkDocumentLinks(files, read) {
  const destinations = new Set(files)
  for (const file of files) {
    for (let dir = posix.dirname(file); dir !== '.' && dir !== '/'; dir = posix.dirname(dir)) {
      destinations.add(dir)
    }
  }
  let checked = 0
  for (const file of files.filter((name) => name.endsWith('.md'))) {
    for (const [, href] of read(file).matchAll(/\[[^\]\n]*\]\(([^)\n]+)\)/g)) {
      const target = href.split('#')[0]
      if (!target || /^[a-z]+:/i.test(target)) continue
      const path = posix.join(posix.dirname(file), decodeURIComponent(target)).replace(/\/$/, '')
      if (!destinations.has(path)) throw Error('Missing link target in ' + file + ' -> ' + path)
      checked++
    }
  }
  return checked
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const git = (...args) => execFileSync('git', args, { cwd: root, encoding: 'utf8' })
  const files = git('ls-files', '-z').split('\0').filter(Boolean)
  const blocked = new Set(files.filter(excluded))
  for (const file of git('ls-files', '-ci', '-z', '--exclude-per-directory=.gitignore').split('\0')) {
    if (file) blocked.add(file)
  }
  if (blocked.size) {
    for (const path of blocked) console.error('Excluded path in index', JSON.stringify(path))
    process.exitCode = 1
  } else {
    const read = (file) => git('show', ':' + file)
    const version = checkVersions(read)
    const links = checkDocumentLinks(files, read)
    console.log('Checked ' + files.length + ' indexed paths, ' + links + ' document links and version ' + version)
  }
}
