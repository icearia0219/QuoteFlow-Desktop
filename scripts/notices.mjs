// Reproduce the offline notices for the Windows x64 builds. No downloads.
import { execFileSync } from 'node:child_process'
import { existsSync, readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const output = join(root, 'docs', 'ThirdPartyNotices.txt')
const env = {
  ...process.env,
  GOOS: 'windows',
  GOARCH: 'amd64',
  CGO_ENABLED: '0',
  GOTOOLCHAIN: 'local',
  GOPROXY: 'off',
  GOWORK: 'off',
}
const local = join(root, '.tools', 'go', 'bin', 'go.exe')
if (existsSync(local)) {
  env.GOPATH = join(root, '.tools', 'gopath')
  env.GOCACHE = join(root, '.tools', 'cache')
}
const go = (...args) =>
  execFileSync(existsSync(local) ? local : 'go', args, { cwd: root, encoding: 'utf8', env }).trim()
const load = (path) => readFileSync(path, 'utf8').replace(/\r\n?/g, '\n').replace(/[ \t]+$/gm, '').trim()
const json = (path) => JSON.parse(load(path))
const blocks = new Map()
function include(label, dir) {
  const files = readdirSync(dir).filter((f) => /^(LICENSE|COPYING|NOTICE|PATENTS|COPYRIGHT)(\.(md|txt))?$/i.test(f))
  if (!files.some((f) => /^(LICENSE|COPYING)/i.test(f))) throw Error('Missing license for ' + label)
  for (const file of files.sort()) {
    const text = load(join(dir, file))
    if (!text) throw Error('Empty license for ' + label)
    if (!blocks.has(text)) blocks.set(text, [])
    blocks.get(text).push(label + ' / ' + file)
  }
}
const goroot = go('env', 'GOROOT')
include('Go standard library and runtime', goroot)
const template = '{{if .Standard}}std|{{.ImportPath}}{{else if and .Module (not .Module.Main)}}{{.Module.Path}} {{.Module.Version}}|{{.Module.Dir}}{{end}}'
const listed = go('list', '-mod=readonly', '-deps', '-tags=nomsgpack', '-f', template, '.', './cmd/qfmailcheck')
const modules = new Map()
const internal = new Set()
for (const line of listed.split(/\r?\n/)) {
  if (!line) continue
  const [label, dir] = line.split('|')
  if (label === 'std') {
    // Include separate notices inside imported standard-library subtrees.
    let path = dir
    while (path.includes('/')) {
      if (existsSync(join(goroot, 'src', path, 'LICENSE'))) internal.add(path)
      path = path.slice(0, path.lastIndexOf('/'))
    }
  } else {
    if (!dir || !label.includes(' v')) throw Error('Unresolved Go module ' + label)
    modules.set(label, dir)
  }
}
if (!modules.size) throw Error('No external Go modules found')
for (const name of [...internal].sort()) include('Go src/' + name, join(goroot, 'src', name))
for (const name of [...modules.keys()].sort()) include(name, modules.get(name))

const packages = json(join(root, 'web', 'package-lock.json')).packages
const npm = Object.keys(packages).filter((key) => key && !packages[key].dev)
// Include the build tools whose helpers can appear in generated JS.
for (const key of [...npm, 'node_modules/vite', 'node_modules/rollup', 'node_modules/esbuild'].sort()) {
  const dir = join(root, 'web', key)
  const installed = json(join(dir, 'package.json'))
  if (installed.version !== packages[key].version) throw Error('Version mismatch for ' + key)
  include(installed.name + ' ' + installed.version, dir)
}
const lines = [
  'QuoteFlow | Third-party notices for Windows x64',
  'Generated from local dependencies by scripts/notices.mjs.',
  'Identical license texts are grouped. The following components retain their own terms.',
  'For the desktop application see also LICENSE.electron.txt and LICENSES.chromium.html.',
]
for (const [text, components] of blocks) lines.push('', '='.repeat(72), ...components, '', text)
const content = lines.join('\n') + '\n'
if (process.argv.includes('--check')) {
  if (load(output) !== content.trim()) throw Error('Notices are stale. Run node scripts/notices.mjs to regenerate.')
} else {
  writeFileSync(output, content)
}
console.log('Third-party notices:', modules.size, 'Go modules,', npm.length, 'web packages, plus runtime and helpers')
