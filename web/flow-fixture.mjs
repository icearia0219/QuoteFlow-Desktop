import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { existsSync } from 'node:fs'
import { mkdtemp, readFile, realpath, rm, writeFile } from 'node:fs/promises'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { basename, dirname, join, resolve } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { chromium } from 'playwright-core'

export async function withWorkspace(run) {
  const root = fileURLToPath(new URL('../', import.meta.url))
  const binary = resolve(root, process.env.QF_SMOKE_BINARY || 'QuoteFlow.exe')
  const cwd = resolve(root, process.env.QF_SMOKE_ROOT || '.')
  assert(
    existsSync(binary) && existsSync(join(cwd, 'web/dist/index.html')),
    'Build the server and web/dist first'
  )
  const env = Object.fromEntries(Object.entries(process.env).filter(([name]) => !/^QUOTEFLOW_/i.test(name)))
  const probe = createServer().listen(0, '127.0.0.1')
  await once(probe, 'listening')
  const port = probe.address().port
  await new Promise((resolve) => probe.close(resolve))
  const origin = 'http://127.0.0.1:' + port
  const tempRoot = resolve(tmpdir())
  const dir = await mkdtemp(join(tempRoot, 'quoteflow-flow-'))
  env.QUOTEFLOW_DATA = join(dir, 'isolated.json')
  env.QUOTEFLOW_PORT = String(port)
  let server, browser
  async function stopServer() {
    if (server?.pid && server.exitCode === null && server.signalCode === null) {
      const ended = once(server, 'exit')
      server.kill()
      await ended
    }
  }
  async function restartServer() {
    await stopServer()
    server = spawn(binary, [], { cwd, env, windowsHide: true, stdio: 'inherit' })
    await once(server, 'spawn')
    for (let i = 0; i < 80; i++) {
      if (server.exitCode !== null) throw Error('Test server exited with ' + server.exitCode)
      if (existsSync(env.QUOTEFLOW_DATA) && (await fetch(origin + '/api/health').catch(() => null))?.ok) break
      if (i === 79) throw Error('Isolated server did not start')
      await delay(125)
    }
  }
  // Date-sensitive scenarios can populate an existing test-only workspace
  // while its server is stopped. The file must be inside this run's temp dir.
  async function seedTeam(team, change) {
    assert.match(team, /^team[0-9a-f]{16}$/)
    await stopServer()
    const path = await realpath(join(env.QUOTEFLOW_DATA + '.teams', team + '.json'))
    assert.equal(dirname(path), join(await realpath(dir), 'isolated.json.teams'))
    const snapshot = JSON.parse(await readFile(path, 'utf8'))
    change(snapshot)
    await writeFile(path, JSON.stringify(snapshot))
    await restartServer()
  }
  try {
    await restartServer()
    browser = await chromium.launch({ channel: 'chrome', headless: true, env })
    const page = await browser.newPage({ viewport: { width: 1360, height: 900 } })
    await page.route('**/*', (route) =>
      new URL(route.request().url()).origin === origin ? route.continue() : route.abort()
    )
    page.setDefaultTimeout(7000)
    const errors = []
    page.on('pageerror', (e) => errors.push(e.message))
    const button = (name) => page.getByRole('button', { name, exact: true })
    const dialog = page.getByRole('dialog')
    const state = async () => (await page.request.get(origin + '/api/state')).json()
    const open = async (route, heading) => {
      await page.goto(origin + '/#' + route)
      await page.getByRole('heading', { name: heading, exact: true }).waitFor()
    }
    const narrow = async () => {
      await page.setViewportSize({ width: 360, height: 800 })
      await delay(260)
      const overflow = await page.evaluate(() =>
        [document.documentElement, ...document.querySelectorAll('dialog[open]')].some(
          (e) => e.scrollWidth > e.clientWidth + 1
        )
      )
      assert(!overflow, 'horizontal overflow at ' + new URL(page.url()).hash)
      await page.setViewportSize({ width: 1360, height: 900 })
    }
    await page.goto(origin)
    await button('进入演示工作区').click()
    await page.getByRole('heading', { name: '今天想给谁报价？' }).waitFor()
    const shot = async (name) => {
      if (process.env.QF_TEST_SHOTS)
        await page.screenshot({
          path: join(process.env.QF_TEST_SHOTS, name + '.png'),
          animations: 'disabled',
        })
    }
    await run({ origin, root, page, open, button, state, narrow, dialog, shot, restartServer, seedTeam })
    assert.deepEqual(errors, [])
  } finally {
    await browser?.close().catch(() => {})
    await stopServer()
    assert.equal(dirname(dir), tempRoot)
    assert.match(basename(dir), /^quoteflow-flow-[A-Za-z0-9]{6}$/)
    await rm(dir, { recursive: true, force: true, maxRetries: 3 })
  }
}
