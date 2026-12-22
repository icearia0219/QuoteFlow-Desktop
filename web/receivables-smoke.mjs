// Run with node web/receivables-smoke.mjs after a web build. The test only
// uses disposable demo data, isolated local requests and an in-memory clipboard.
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { existsSync } from 'node:fs'
import { mkdir, mkdtemp, rm } from 'node:fs/promises'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { basename, dirname, join, resolve } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { chromium } from 'playwright-core'

const root = fileURLToPath(new URL('../', import.meta.url))
const binary = resolve(root, process.env.QF_SMOKE_BINARY || 'QuoteFlow.exe')
const cwd = resolve(root, process.env.QF_SMOKE_ROOT || '.')
assert(
  existsSync(binary) && existsSync(join(cwd, 'web/dist/index.html')),
  'Build the server and web app first'
)
const env = Object.fromEntries(Object.entries(process.env).filter(([k]) => !/^QUOTEFLOW_/i.test(k)))
const probe = createServer().listen(0, '127.0.0.1')
await once(probe, 'listening')
const port = probe.address().port
await new Promise((resolve) => probe.close(resolve))
const origin = 'http://127.0.0.1:' + port
const tempRoot = resolve(tmpdir())
const dir = await mkdtemp(join(tempRoot, 'quoteflow-receivables-'))
env.QUOTEFLOW_DATA = join(dir, 'isolated.json')
env.QUOTEFLOW_PORT = String(port)
let server, browser
try {
  server = spawn(binary, [], { cwd, env, windowsHide: true, stdio: 'inherit' })
  await once(server, 'spawn')
  for (let i = 0; i < 80; i++) {
    if (server.exitCode !== null) throw Error('Server exited ' + server.exitCode)
    if (existsSync(env.QUOTEFLOW_DATA) && (await fetch(origin + '/api/health').catch(() => null))?.ok) break
    if (i === 79) throw Error('Test workspace unavailable')
    await delay(125)
  }
  browser = await chromium.launch({ channel: 'chrome', headless: true, env })
  const page = await browser.newPage({ viewport: { width: 1360, height: 900 } })
  await page.route('**/*', (route) =>
    new URL(route.request().url()).origin === origin ? route.continue() : route.abort()
  )
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'clipboard', {
      value: {
        writeText: async (text) => {
          window.__qfText = text
        },
      },
    })
  })
  page.setDefaultTimeout(8000)
  const errors = []
  page.on('pageerror', (e) => errors.push(e.message))
  const button = (name, within = page) => within.getByRole('button', { name, exact: true })
  const dialog = page.getByRole('dialog')
  const rows = page.locator('.ar-table tbody tr')
  const card = (status) => page.locator('.ar-totals button[data-status="' + status + '"]')
  const deposit = rows.filter({ hasText: '· 定金' })
  const tail = rows.filter({ hasText: '· 尾款' })
  const full = rows.filter({ hasText: '· 全款' })
  const shot = async (name) => {
    const out = process.env.QF_RECEIVABLES_SHOTS
    if (!out) return
    await mkdir(out, { recursive: true })
    await page.screenshot({ animations: 'disabled', path: join(out, 'receivables-' + name + '.png') })
  }
  const narrow = async (name) => {
    await page.setViewportSize({ width: 360, height: 830 })
    await delay(300)
    assert(
      await page.evaluate(() =>
        [document.documentElement, ...document.querySelectorAll('dialog[open]')].every(
          (el) => el.scrollWidth <= el.clientWidth + 1
        )
      ),
      'narrow overflow: ' + name
    )
    await shot(name)
    await page.setViewportSize({ width: 1360, height: 900 })
  }
  await page.goto(origin)
  await button('进入演示工作区').click()
  await page.goto(origin + '/#receivables')
  await page.getByText(/暂无未收款项/).waitFor()
  const state = async () => (await page.request.get(origin + '/api/state')).json()
  const initial = await state()
  const post = async (path, data) => {
    const response = await page.request.post(origin + '/api/' + path, {
      headers: { 'X-QuoteFlow-User': initial.user.id },
      data,
    })
    assert.equal(response.status(), 200, await response.text())
    return response.json()
  }
  const date = (n) =>
    new Date(Date.parse(initial.today + 'T00:00:00Z') + n * 86400000).toISOString().slice(0, 10)
  const create = (id, deposit) => {
    const q = initial.quotes.find((q) => q.id === id)
    return post('orders', {
      action: 'create',
      customerId: q.customerId,
      quoteId: q.id,
      quoteVersion: q.version,
      quoteRevision: q.revision,
      deposit,
    })
  }
  const order = await create('QT-1026', 40000)
  const other = await create('QT-1021', 0)
  await page.reload()
  await full.waitFor()
  assert.equal(await rows.count(), 3)
  await button('设置约定', deposit).click()
  const first = dialog.getByLabel('定金日')
  const final = dialog.getByLabel('尾款日')
  await first.fill(date(-3))
  await final.fill(date(-4))
  assert(await button('保存约定').isDisabled())
  await final.fill(date(1))
  await dialog.getByLabel('内部备注').fill('TEST-INTERNAL-ONLY')
  await narrow('edit')
  await button('保存约定').click()
  await deposit.getByText('已逾期 3 天').waitFor()
  assert.equal(await button('核对话术', tail).count(), 0)
  await button('设置约定', full).click()
  await dialog.getByLabel('全款日').fill(date(0))
  await button('保存约定').click()
  await full.getByText('今日应收').waitFor()
  if (process.env.QF_RECEIVABLES_SHOTS) await page.locator('.toast').waitFor({ state: 'hidden' })
  await shot('overview')
  await narrow('list')
  console.log('PASS  Receivables empty state, split dates, calendar buckets and narrow layouts')
  await page.getByLabel('筛选应收客户').selectOption(order.customerId)
  assert.equal(await rows.count(), 2)
  assert.match(await card('').innerText(), /2,440\.00/)
  assert.match(await card('已逾期').innerText(), /400\.00/)
  assert.match(await card('未到期').innerText(), /2,040\.00/)
  await card('已逾期').click()
  assert.equal(await rows.count(), 1)
  const download = page.waitForEvent('download')
  const response = page.waitForResponse((r) => r.url().includes('/api/receivables.xlsx?'))
  await button('导出对账').click()
  const exported = await response
  const params = new URL(exported.url()).searchParams
  assert.equal(params.get('status'), '已逾期')
  assert.equal(params.get('customer'), order.customerId)
  assert.equal(exported.status(), 200)
  assert.match((await download).suggestedFilename(), /^应收对账-\d{4}-\d{2}-\d{2}\.xlsx$/)
  await button('核对话术', deposit).click()
  await dialog.getByText(/400\.00 元定金/).waitFor()
  await button('复制话术').click()
  await dialog.waitFor({ state: 'hidden' })
  const copied = await page.evaluate(() => window.__qfText)
  assert.match(copied, /400\.00 元定金/)
  assert.doesNotMatch(copied, /SO-|QT-|TEST-|逾期/)
  console.log('PASS  Customer totals, scoped Excel export and private reconciliation wording')
  await button('核对话术', deposit).click()
  await dialog.getByText(/400\.00 元定金/).waitFor()
  await post('orders', {
    action: 'receive',
    orderId: order.id,
    revision: order.revision,
    amount: 25001,
    reference: 'TEST-AR-01',
  })
  await page.evaluate(() => {
    window.__qfText = ''
  })
  await button('复制话术').click()
  await dialog.getByRole('alert').waitFor()
  assert.equal(await page.evaluate(() => window.__qfText), '')
  await dialog.locator('.actions button').first().click()
  await deposit.getByText('¥149.99').waitFor()
  await button('修改约定', deposit).click()
  await dialog.getByLabel('暂停此订单的对客话术').check()
  await button('保存约定').click()
  await deposit.getByText('已暂停联系').waitFor()
  assert.equal(await button('核对话术', deposit).count(), 0)
  await button('登记收款', deposit).click()
  await dialog.getByRole('button', { name: /补足定金/ }).click()
  assert.equal(await dialog.getByLabel('本次到账金额（元）').inputValue(), '149.99')
  await dialog.getByLabel('收款凭证号').fill('TEST-AR-02')
  await dialog.getByRole('checkbox').check()
  await button('确认到账').click()
  await page.getByText('暂无符合条件的款项', { exact: false }).waitFor()
  await card('').click()
  await tail.waitFor()
  assert.equal(await rows.count(), 1)
  assert.match(await card('').innerText(), /2,040\.00/)
  assert.equal(await button('核对话术', tail).count(), 0)
  await page.goto(origin + '/#receivables/' + other.id)
  await full.waitFor()
  assert.equal(await rows.count(), 1)
  await button('修改约定', full).click()
  await post('orders', { action: 'cancel', orderId: other.id, revision: other.revision })
  await button('保存约定').click()
  await button('关闭并刷新').click()
  await page.getByText(/该订单暂无未收款项/).waitFor()
  console.log(
    'PASS  Stale copy blocked, contact pause, exact deposit settlement and cancelled agreement conflict'
  )
  assert.deepEqual(errors, [])
} finally {
  await browser?.close().catch(() => {})
  if (server?.pid && server.exitCode === null && server.signalCode === null) {
    const ended = once(server, 'exit')
    server.kill()
    await ended
  }
  assert.equal(dirname(dir), tempRoot)
  assert.match(basename(dir), /^quoteflow-receivables-[A-Za-z0-9]{6}$/)
  await rm(dir, { recursive: true, force: true, maxRetries: 3 })
}
