// After building the web app and server, run node web/stock-smoke.mjs.
// QF_SMOKE_BINARY and QF_SMOKE_ROOT can point at isolated builds.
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
  'Build the server and web/dist first'
)
const env = Object.fromEntries(Object.entries(process.env).filter(([name]) => !/^QUOTEFLOW_/i.test(name)))
const probe = createServer().listen(0, '127.0.0.1')
await once(probe, 'listening')
const port = probe.address().port
await new Promise((resolve) => probe.close(resolve))
const origin = 'http://127.0.0.1:' + port
const tempRoot = resolve(tmpdir())
const dir = await mkdtemp(join(tempRoot, 'quoteflow-stock-'))
env.QUOTEFLOW_DATA = join(dir, 'isolated.json')
env.QUOTEFLOW_PORT = String(port)
let server, browser
try {
  server = spawn(binary, [], { cwd, env, windowsHide: true, stdio: 'ignore' })
  await once(server, 'spawn')
  for (let i = 0; i < 80; i++) {
    if (server.exitCode !== null) throw Error('Test server exited with ' + server.exitCode)
    if (existsSync(env.QUOTEFLOW_DATA) && (await fetch(origin + '/api/health').catch(() => null))?.ok) break
    if (i === 79) throw Error('Isolated server did not start')
    await delay(125)
  }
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

  const api = origin + '/api/'
  const state = async () => (await page.request.get(api + 'state')).json()
  const ledger = async () => (await page.request.get(api + 'stock/BG-01')).json()
  const put = async (route, data) => {
    const response = await page.request.post(api + route, {
      headers: { Origin: origin, 'X-QuoteFlow-User': (await state()).user.id },
      data,
    })
    assert.equal(response.status(), 200, await response.text())
    return response.json()
  }
  const enter = async (name, status = 200) => {
    const pending = page.waitForResponse((r) => r.url() === api + 'stock' && r.request().method() === 'POST')
    await button(name).click()
    const response = await pending
    assert.equal(response.status(), status, await response.text())
    if (status === 200) await dialog.waitFor({ state: 'hidden' })
    return response.json()
  }
  const narrow = async () => {
    await page.setViewportSize({ width: 360, height: 800 })
    await delay(260)
    assert(
      !(await page.evaluate(() =>
        [document.documentElement, ...document.querySelectorAll('dialog[open]')].some(
          (el) => el.scrollWidth > el.clientWidth + 1
        )
      )),
      'overflow at ' + page.url()
    )
    await page.setViewportSize({ width: 1360, height: 900 })
  }
  const shot = async (name) => {
    if (!process.env.QF_STOCK_SHOTS) return
    await page.locator('.toast').waitFor({ state: 'hidden' })
    await mkdir(process.env.QF_STOCK_SHOTS, { recursive: true })
    await page.screenshot({ animations: 'disabled', path: join(process.env.QF_STOCK_SHOTS, name + '.png') })
  }
  await page.goto(origin)
  await button('进入演示工作区').click()
  await page.getByRole('heading', { name: '今天想给谁报价？' }).waitFor()
  await page.locator('a[href="#stock"]').first().click()
  const list = page.locator('.stock-table tbody tr')
  const bag = list.filter({ hasText: 'BG-01' })
  const reason = dialog.getByLabel('操作原因')
  const ref = dialog.getByLabel('入库单号')
  const received = dialog.getByLabel(/本次入库数量/)
  const measured = dialog.getByLabel(/实盘在库总量/)
  const history = page.locator('.stock-movement')
  await bag.waitFor()
  assert.equal(await list.count(), 10)
  await narrow()
  await button('设置安全库存 BG-01').click()
  await reason.fill('旺季备货')
  for (const value of ['-5', '10.5', '1000001', '1e3', '0']) {
    await dialog.getByLabel(/安全库存数量/).fill(value)
    assert(await button('保存安全库存').isDisabled())
  }
  await dialog.getByLabel(/安全库存数量/).fill('6500')
  await dialog.getByText(/仍需补货 300/).waitFor()
  await narrow()
  await enter('保存安全库存')
  await bag.locator('.stock-alert').filter({ hasText: '300' }).waitFor()
  await shot('stock-home')
  await page.getByRole('button', { name: /待补货/ }).click()
  assert.equal(await list.count(), 1)
  const search = page.getByLabel('搜索商品或编码')
  await search.fill('不存在')
  await button('清除筛选').click()
  await search.fill('bg-01')
  assert.equal(await list.count(), 1)
  await bag.getByRole('button', { name: '盘点' }).click()
  await measured.fill('6100')
  await reason.fill('月末核对')
  assert(await button('确认盘点').isDisabled())
  await dialog.getByRole('checkbox').check()
  await put('stock', {
    action: 'restock',
    productId: 'BG-01',
    revision: 2,
    reference: 'IN-01',
    reason: '分批验收入库',
    quantity: 100,
  })
  await enter('确认盘点', 409)
  assert.equal(await measured.inputValue(), '6100')
  await button('刷新核对').click()
  await bag.locator('.stock-alert').filter({ hasText: '200' }).waitFor()
  assert.equal((await ledger()).row.stock, 6300)
  console.log('PASS  Stock safety gap, filtering, narrow layout and stale count protection')
  await bag.getByRole('button', { name: '入库' }).click()
  await page.getByRole('button', { name: /填入建议补货量/ }).click()
  assert.equal(await received.inputValue(), '200')
  await reason.fill('补足安全库存')
  await ref.fill('in-01')
  await enter('确认入库', 400)
  await dialog.getByRole('alert').filter({ hasText: '单号' }).waitFor()
  await ref.fill('IN-02')
  assert.equal(await dialog.getByRole('alert').count(), 0)
  await shot('stock-receive')
  await narrow()
  const receipt = await enter('确认入库')
  await bag.getByText('充足').waitFor()
  await bag.getByRole('link', { name: '流水' }).click()
  await history.filter({ hasText: 'IN-02' }).waitFor()
  await page.getByText(/期初库存/).waitFor()
  assert.equal(await history.count(), 3)
  await history.first().locator('a.run-link').click()
  await page.locator('.run-detail').waitFor()
  assert.equal(new URL(page.url()).hash, '#logs/' + receipt.traceId)
  await page.goBack()
  await history.filter({ hasText: 'IN-02' }).waitFor()
  await button('盘点库存').click()
  await measured.fill('6400')
  await reason.fill('月末实盘扣除破损包装')
  await dialog.getByRole('checkbox').check()
  await measured.fill('6399')
  assert(!(await dialog.getByRole('checkbox').isChecked()))
  await measured.fill('6400')
  await dialog.getByRole('checkbox').check()
  await enter('确认盘点')
  await history.filter({ hasText: '月末实盘' }).waitFor()
  assert.equal((await ledger()).row.shortfall, 100)
  console.log('PASS  Inbound reference deduplication, confirmed stocktake, baseline and trace lookup')
  const quote = (await state()).quotes.find((q) => q.id === 'QT-1026')
  const order = await put('orders', {
    action: 'create',
    quoteId: quote.id,
    customerId: quote.customerId,
    quoteRevision: quote.revision,
    quoteVersion: quote.version,
  })
  await page.reload()
  await page.locator('.stock-holds a[href="#orders/' + order.id + '"]').waitFor()
  await history.first().filter({ hasText: '订单预占' }).waitFor()
  assert.equal((await ledger()).row.shortfall, 600)
  await shot('stock-history')
  await narrow()
  await button('盘点库存').click()
  await measured.fill('499')
  await reason.fill('预占保护测试')
  await dialog.getByRole('alert').filter({ hasText: '预占量' }).waitFor()
  assert(await button('确认盘点').isDisabled())
  await button('取消').click()
  await page.locator('.stock-holds a').click()
  await page.locator('.order-detail').waitFor()
  await put('orders', { action: 'cancel', orderId: order.id, revision: order.revision })
  await page.goBack()
  await history.first().filter({ hasText: '取消预占' }).waitFor()
  assert.equal(await page.locator('.stock-holds').count(), 0)
  assert.equal((await ledger()).row.shortfall, 100)
  console.log('PASS  Order hold, minimum count, linked dispatch page and cancellation release')
  assert.deepEqual(errors, [])
} finally {
  await browser?.close().catch(() => {})
  if (server?.pid && server.exitCode === null && server.signalCode === null) {
    const ended = once(server, 'exit')
    server.kill()
    await ended
  }
  assert.equal(dirname(dir), tempRoot)
  assert.match(basename(dir), /^quoteflow-stock-[A-Za-z0-9]{6}$/)
  await rm(dir, { recursive: true, force: true, maxRetries: 3 })
}
