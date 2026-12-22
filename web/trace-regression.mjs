// A real loopback provider fixture, isolated server and a cold restart.
// Never reads user workspaces or credentials. Optional outputs are synthetic.
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { createServer } from 'node:http'
import { randomUUID } from 'node:crypto'
import { mkdir, rmdir, mkdtemp, rm, writeFile, readFile } from 'node:fs/promises'
import { basename, dirname, join, resolve } from 'node:path'
import { tmpdir } from 'node:os'
import { setTimeout as delay } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { chromium } from 'playwright-core'

const root = fileURLToPath(new URL('../', import.meta.url))
const data = await mkdtemp(join(tmpdir(), 'qf-trace-'))
const fixtureKey = 'synthetic-test-only'
let holding = false
let calls = 0,
  valid = false,
  server,
  browser
const service = createServer(async (req, res) => {
  const body = []
  for await (const buf of req) body.push(buf)
  const input = JSON.parse(Buffer.concat(body).toString())
  assert.equal(req.headers.authorization, 'Bearer ' + fixtureKey)
  const initial = input.messages.at(-1).role === 'user'
  const query = initial
    ? { name: 'search_products', arguments: '{"query":"牛皮纸袋"}' }
    : {
        name: 'propose',
        arguments: JSON.stringify({
          changes: [{ sku: 'BG-01', action: 'set', qty: 500, evidence: '牛皮纸袋500个' }],
          questions: [],
        }),
      }
  const message = { role: 'assistant' }
  calls++
  if (holding) return
  if (initial || valid) message.tool_calls = [{ id: 'fixture' + calls, type: 'function', function: query }]
  else message.content = 'synthetic-private-provider-text'
  res.setHeader('Content-Type', 'application/json')
  res.end(
    JSON.stringify({
      choices: [{ message }],
      usage: { prompt_tokens: 33, completion_tokens: 7, total_tokens: 40 },
    })
  )
})
const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !/^QUOTEFLOW_/i.test(key)))
async function stop() {
  if (!server?.pid || server.exitCode !== null || server.signalCode !== null) return
  const ended = once(server, 'exit')
  server.kill()
  await ended
}
try {
  service.listen(0, '127.0.0.1')
  await once(service, 'listening')
  const free = createServer().listen(0, '127.0.0.1')
  await once(free, 'listening')
  const port = free.address().port
  await new Promise((resolve) => free.close(resolve))
  const url = 'http://127.0.0.1:' + port
  const start = async () => {
    server = spawn(resolve(root, process.env.QF_SMOKE_BINARY || 'QuoteFlow.exe'), [], {
      windowsHide: true,
      cwd: process.env.QF_SMOKE_ROOT || root,
      stdio: 'ignore',
      env: {
        ...env,
        QUOTEFLOW_DISABLE_REMINDERS: '1',
        QUOTEFLOW_PORT: String(port),
        QUOTEFLOW_BASE_URL: 'http://127.0.0.1:' + service.address().port,
        QUOTEFLOW_MODEL: 'local-fixture',
        QUOTEFLOW_API_KEY: fixtureKey,
        QUOTEFLOW_DATA: join(data, 'scratch.json'),
      },
    })
    await once(server, 'spawn')
    for (let i = 0; i < 80; i++) {
      if (server.exitCode !== null) throw Error('isolated server stopped')
      if ((await fetch(url + '/api/health').catch(() => null))?.ok) return
      await delay(120)
    }
    throw Error('isolated server unavailable')
  }
  await start()
  browser = await chromium.launch({ channel: 'chrome', headless: true, env })
  const page = await browser.newPage({ viewport: { width: 1420, height: 1050 } })
  page.setDefaultTimeout(6500)
  const login = async () => {
    const response = await page.request.post(url + '/api/auth/demo', { data: {} })
    assert.equal(response.status(), 200)
    return (await response.json()).user.id
  }
  const out = process.env.QF_TRACE_EXAMPLES
  if (out) await mkdir(out, { recursive: true })
  const get = async (path) => (await page.request.get(url + '/api/' + path)).json()
  const button = (name) => page.getByRole('button', { name, exact: true })
  const post = async (path, data, id = '') =>
    page.request.post(url + '/api/' + path, { headers: { 'X-QuoteFlow-User': id }, data })
  const shot = async (name) => {
    if (out) await page.screenshot({ path: join(out, name + '.png'), animations: 'disabled' })
  }
  // An empty directory in place of today's JSONL file blocks only the
  // disposable demo journal. The business store remains writable.
  const date = new Intl.DateTimeFormat('sv-SE', { timeZone: 'Asia/Shanghai' }).format(new Date())
  assert.match(date, /^\d{4}-\d{2}-\d{2}$/)
  const blocked = join(data, 'scratch.json.traces', 'demo', date + '.jsonl')
  await mkdir(blocked, { recursive: true })
  const previous = await login()
  const changed = await post('customers', { name: '恢复测试客户' }, previous)
  assert.equal(changed.status(), 200)
  assert.equal(changed.headers()['x-trace-storage'], 'failed')
  const committed = changed.headers()['x-trace-id']
  const before = await get('state')
  const blockedPage = await get('traces')
  assert.equal(blockedPage.pendingTraces, 1)
  await stop()
  await rmdir(blocked)
  await start()
  const actor = await login()
  const restored = await get('traces/' + committed)
  assert(restored.committed && restored.recovered)
  assert.equal(restored.httpStatus, 0)
  assert.equal((await get('state')).revision, before.revision)
  assert.equal((await get('state')).customers.filter((c) => c.name === '恢复测试客户').length, 1)
  await page.goto(url + '/#logs/' + committed)
  await page.locator('.run-detail .recovered').waitFor()
  await shot('recovered-trace')
  console.log('PASS  Crash between business commit and journal delivery, no duplicated customer')
  // Run one normal inquiry for a durable member. Reopen it after a cold restart.
  const user = { username: 'fixture.owner', password: randomUUID(), name: '林悠', teamName: '示例团队' }
  const registered = await post('auth/register', user)
  const owner = (await registered.json()).user.id
  await post('customers', { name: '示例客户' }, owner)
  const paper = { ...before.products.find((p) => p.sku === 'BG-01'), id: '' }
  assert.equal((await post('products', paper, owner)).status(), 200)
  const customerId = (await get('state')).customers[0].id
  valid = true
  const saved = await post('analyze', { customerId, message: '牛皮纸袋500个' }, owner)
  const source = saved.headers()['x-trace-id']
  assert.equal((await saved.json()).draft.total, 100000)
  assert.equal(calls, 2)
  await stop()
  await start()
  assert.equal((await post('auth/login', user)).status(), 200)
  await page.goto(url + '/#home')
  await page.reload()
  await button('继续上次询价').click()
  await page.locator('.inquiry-entry[data-trace-id="' + source + '"]').waitFor()
  await shot('resume-picker')
  await button('恢复询价').click()
  await page.locator('.inquiry-hint').first().waitFor()
  assert((await page.locator('p.reply').innerText()).includes('1000 元'))
  assert.equal(calls, 2)
  await shot('resumed')
  const activeProduct = (await get('state')).products[0]
  activeProduct.stock++
  assert.equal((await post('products', activeProduct, owner)).status(), 200)
  await page.goto(url + '/#home')
  await button('继续上次询价').click()
  await page.locator('.inquiry-entry[data-stale="true"]').waitFor()
  await button('重新核价').click()
  await page.locator('.composer textarea').waitFor()
  assert.equal(await page.locator('.composer textarea').inputValue(), '牛皮纸袋500个')
  assert.equal(await page.locator('p.reply').count(), 0)
  assert.equal(calls, 2)
  await page.goto(url + '/#home')
  await button('继续上次询价').click()
  page.once('dialog', (d) => d.accept())
  await button('移除').click()
  await page.locator('.inquiry-entry').waitFor({ state: 'detached' })
  assert.equal((await get('inquiries')).items.length, 0)
  console.log('PASS  Resume own result after login without model calls, block stale reply, discard')
  // Hold the first HTTP exchange until the browser cancels the request.
  await page.reload()
  await page.getByLabel('客户询价').fill('牛皮纸袋500个')
  holding = true
  await button('解析询价').click()
  for (let i = 0; i < 100 && calls === 2; i++) await delay(30)
  assert.equal(calls, 3)
  await button('停止解析').click()
  await page.locator('.analysis-paused').waitFor()
  assert.equal(await page.getByLabel('客户询价').inputValue(), '牛皮纸袋500个')
  let cancelled
  for (let i = 0; i < 80; i++) {
    cancelled = (await get('traces?operation=analyze&status=cancelled')).items[0]
    if (cancelled) break
    await delay(60)
  }
  assert(cancelled && !cancelled.committed, 'server must observe browser abort')
  assert.equal((await get('inquiries')).items.length, 0)
  assert.equal(calls, 3)
  await shot('cancelled')
  holding = false
  console.log('PASS  Stop active provider exchange, preserve input, no retry or checkpoint')
  await page.goto('about:blank')
  const demo = await login()
  const baseline = calls
  const records = []
  for (const success of [true, false]) {
    valid = success
    const res = await page.request.post(url + '/api/analyze', {
      headers: { 'X-QuoteFlow-User': demo },
      data: { customerId: 'c01', message: '牛皮纸袋500个' },
    })
    assert.equal(res.status(), 200)
    const answer = await res.json()
    const id = res.headers()['x-trace-id']
    assert.equal(answer.traceId, id)
    assert.equal(answer.draft.total, 100000)
    const detail = await (await page.request.get(url + '/api/traces/' + id)).json()
    assert.equal(detail.status, success ? 'success' : 'fallback')
    assert.equal(detail.engine, success ? 'model' : 'local')
    assert.equal(detail.code, success ? undefined : 'no_tool')
    assert.deepEqual(
      detail.spans.filter((s) => s.kind === 'tool').map((s) => s.name),
      success ? ['search_products', 'propose'] : ['search_products']
    )
    assert.equal(detail.modelCalls, 2)
    assert.equal(detail.totalTokens, 80)
    assert(!/synthetic-|牛皮纸袋/.test(JSON.stringify(detail)))
    records.push(detail)
  }
  assert.equal(calls, baseline + 4)
  await stop()
  await start()
  assert.equal((await page.request.get(url + '/api/traces')).status(), 401)
  await login()
  for (const r of records)
    assert.deepEqual(await (await page.request.get(url + '/api/traces/' + r.id)).json(), r)
  assert.equal(calls, baseline + 4)
  console.log('PASS  Two equal totals, distinct execution status, full trees preserved across restart')
  for (const r of records) {
    await page.goto(url + '/#logs/' + r.id)
    await page.locator('.run-span').first().waitFor()
    assert.equal(await page.locator('.run-span').count(), r.spans.length)
    if (r.code) await page.locator('.run-code').filter({ hasText: r.code }).first().waitFor()
    const [file] = await Promise.all([
      page.waitForEvent('download'),
      page.getByRole('button', { name: '导出 JSON' }).click(),
    ])
    const exported = JSON.parse(await readFile(await file.path(), 'utf8'))
    assert.equal(exported.id, r.id)
    assert.equal(exported.spans.length, r.spans.length)
    for (const key of ['actorId', 'customerId', 'totalFen', 'quoteId']) assert(!(key in exported))
    if (out) {
      await writeFile(join(out, 'synthetic-' + r.status + '.json'), JSON.stringify(exported, null, 2) + '\n')
      await page.screenshot({
        path: join(out, 'synthetic-' + r.status + '.png'),
        fullPage: true,
        animations: 'disabled',
      })
    }
  }
  console.log('PASS  Redacted success and fallback downloads from restarted app')
} finally {
  await browser?.close()
  await stop()
  service.closeAllConnections()
  service.close()
  assert.equal(dirname(data), resolve(tmpdir()))
  assert.match(basename(data), /^qf-trace-[A-Za-z0-9]{6}$/)
  await rm(data, { recursive: true, force: true, maxRetries: 3 })
}
