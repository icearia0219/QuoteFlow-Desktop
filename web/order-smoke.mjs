// After building the web app and server, run node web/order-smoke.mjs.
// QF_SMOKE_BINARY and QF_SMOKE_ROOT can point at isolated builds.
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { existsSync } from 'node:fs'
import { mkdtemp, rm } from 'node:fs/promises'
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
const dir = await mkdtemp(join(tempRoot, 'quoteflow-orders-'))
env.QUOTEFLOW_DATA = join(dir, 'isolated.json')
env.QUOTEFLOW_PORT = String(port)
let server, browser
try {
  server = spawn(binary, [], { cwd, env, windowsHide: true, stdio: 'inherit' })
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
  const amount = page.getByLabel('本次到账金额（元）')
  const reference = page.getByLabel('收款凭证号')
  const confirm = dialog.getByRole('checkbox')
  const state = async () => (await page.request.get(origin + '/api/state')).json()
  const getOrder = async (quoteId) => (await state()).orders.find((o) => o.quoteId === quoteId)
  const product = async (sku) => (await state()).products.find((p) => p.sku === sku)
  const open = async (route, heading) => {
    await page.goto(origin + '/#' + route)
    await page.getByRole('heading', { name: heading, exact: true }).waitFor()
  }
  const stage = async (text) => page.locator('.order-detail .order-stage').filter({ hasText: text }).waitFor()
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
  const post = async (name, status = 200) => {
    const response = page.waitForResponse(origin + '/api/orders')
    await button(name).click()
    const result = await response
    assert.equal(result.status(), status, await result.text())
    if (status === 200) await dialog.waitFor({ state: 'hidden' })
    return result.json()
  }
  await page.goto(origin)
  await button('进入演示工作区').click()
  await page.getByRole('heading', { name: '今天想给谁报价？' }).waitFor()
  assert.equal((await state()).orders.length, 0)
  await open('orders', '订单履约')
  await page.locator('.order-option').first().waitFor()
  await narrow()
  await open('quote/QT-1026', '报价详情')
  await button('转为订单').click()
  assert(await dialog.getByLabel('全款后发货').isChecked())
  await dialog.getByLabel('定金后发货').check()
  const deposit = dialog.getByLabel('定金金额（元）')
  for (const v of ['-1', '0', '2440', '10.001']) {
    await deposit.fill(v)
    assert(await button('确认转为订单').isDisabled())
  }
  await deposit.fill('400')
  const stock = (await product('BG-01')).stock
  await narrow()
  const order = await post('确认转为订单')
  assert.equal(order.deposit, 40000)
  await stage('待收定金')
  assert(await button('登记发货').isDisabled())
  assert.equal((await state()).quotes.find((q) => q.id === order.quoteId).status, 'won')
  const reserved = await product('BG-01')
  assert.deepEqual([reserved.stock, reserved.reserved], [stock, 500])
  await narrow()
  await open('products', '商品中心')
  await page.locator('tr').filter({ hasText: 'BG-01' }).filter({ hasText: '预占 500' }).first().waitFor()
  await open('quote/QT-1026', '报价详情')
  await page.getByRole('link', { name: '查看订单', exact: true }).first().click()
  await stage('待收定金')
  console.log('PASS  Convert a sent quote, reserve stock, lock quote and validate deposit')

  // Commit a concurrent receipt in the disposable workspace while the form is open.
  await button('登记收款').click()
  await reference.fill('STALE')
  await amount.fill('2450')
  assert(await confirm.isDisabled())
  await amount.fill('100')
  assert(await button('确认到账').isDisabled())
  await confirm.check()
  await amount.fill('101')
  assert(!(await confirm.isChecked()))
  await confirm.check()
  const concurrent = await page.request.post(origin + '/api/orders', {
    headers: { Origin: origin, 'X-QuoteFlow-User': (await state()).user.id },
    data: {
      action: 'receive',
      orderId: order.id,
      revision: order.revision,
      amount: 25000,
      reference: 'TEST-01',
    },
  })
  assert.equal(concurrent.status(), 200, await concurrent.text())
  await post('确认到账', 409)
  await dialog.getByRole('alert').waitFor()
  assert.equal(await amount.inputValue(), '101')
  await button('刷新核对').click()
  await page.locator('.order-receipt').filter({ hasText: 'TEST-01' }).waitFor()
  assert.equal(await button('取消订单').count(), 0)
  assert(await button('登记发货').isDisabled())
  await button('登记收款').click()
  await page.getByRole('button', { name: /补足定金/ }).click()
  assert.equal(await amount.inputValue(), '150.00')
  await reference.fill('test-01')
  await confirm.check()
  await post('确认到账', 400)
  await dialog.getByRole('alert').filter({ hasText: '凭证' }).waitFor()
  assert.equal((await getOrder(order.quoteId)).paid, 25000)
  await reference.fill('TEST-02')
  await confirm.check()
  await narrow()
  await post('确认到账')
  await stage('待发货')
  await button('登记发货').click()
  assert(await button('确认发货').isDisabled())
  await page.getByLabel('运单号或自提说明').fill('TEST-TRACKING')
  await post('确认发货')
  await stage('待收尾款')
  const shipped = await product('BG-01')
  assert.deepEqual([shipped.stock, shipped.reserved || 0], [stock - 500, 0])
  await button('登记收款').click()
  await page.getByRole('button', { name: /填入剩余应收/ }).click()
  assert.equal(await amount.inputValue(), '2040.00')
  await reference.fill('TEST-03')
  await confirm.check()
  const done = await post('确认到账')
  await stage('已完成')
  assert.equal(done.paid, done.total)
  assert.equal(await page.locator('.order-receipt').count(), 3)
  assert.equal(await button('登记收款').count(), 0)
  await page.locator('.order-receipt .run-link').first().click()
  await page
    .locator('.run-detail a[href="#orders/' + done.id + '"]')
    .first()
    .click()
  await stage('已完成')
  await narrow()
  console.log('PASS  Stale and duplicate receipts, deposit, shipping deduction, balance and trace link')

  await open('orders', '订单履约')
  await narrow()
  await button('从报价转单').click()
  await dialog.locator('.order-option').filter({ hasText: 'QT-1016' }).click()
  await post('确认转为订单')
  await stage('待收全款')
  assert.equal((await product('BG-01')).reserved, 1200)
  await button('取消订单').click()
  await post('确认取消并释放库存')
  await stage('已取消')
  const released = await product('BG-01')
  assert.deepEqual([released.stock, released.reserved || 0], [shipped.stock, 0])
  await open('quote/QT-1016', '报价详情')
  assert.equal(await button('转为订单').count(), 0)
  await open('orders', '订单履约')
  await page.getByLabel('订单进度').selectOption('已取消')
  assert.equal(await page.locator('.order-table tbody tr').count(), 1)
  await page.getByLabel('订单进度').selectOption('')
  await page.getByRole('searchbox').fill('TEST-03')
  await page.locator('.order-table a[href="#orders/' + done.id + '"]').waitFor()
  assert.equal(await page.locator('.order-table tbody tr').count(), 1)
  console.log('PASS  Won quote, unpaid cancellation, stock release, progress and receipt search')
  await open('quote/QT-1021', '报价详情')
  await button('转为订单').click()
  const full = await post('确认转为订单')
  await stage('待收全款')
  await button('登记收款').click()
  await amount.fill('0.29')
  await reference.fill('FULL-01')
  await confirm.check()
  assert.equal((await post('确认到账')).paid, 29)
  await page.locator('.order-receipt').filter({ hasText: 'FULL-01' }).waitFor()
  assert(await button('登记发货').isDisabled())
  await button('登记收款').click()
  await page.getByRole('button', { name: /填入剩余应收/ }).click()
  await reference.fill('FULL-02')
  await confirm.check()
  assert.equal((await post('确认到账')).paid, full.total)
  await stage('待发货')
  await button('登记发货').click()
  await page.getByLabel('运单号或自提说明').fill('自提 TEST-02')
  await post('确认发货')
  await stage('已完成')
  await open('products', '商品中心')
  await page.locator('tr').filter({ hasText: 'BX-01' }).getByRole('button', { name: '编辑' }).click()
  await page.getByLabel('库存数量').fill('49')
  await button('保存').click()
  await page.locator('tr').filter({ hasText: 'BX-01' }).filter({ hasText: '可用 49' }).waitFor()
  await open('quote/QT-1015', '报价详情')
  await button('转为订单').click()
  await dialog.getByRole('alert').filter({ hasText: '库存不足' }).waitFor()
  assert(await button('确认转为订单').isDisabled())
  assert.equal(await getOrder('QT-1015'), undefined)
  console.log('PASS  Exact cents, full payment before pickup, insufficient inventory blocks conversion')
  assert.deepEqual(errors, [])
} finally {
  await browser?.close().catch(() => {})
  if (server?.pid && server.exitCode === null && server.signalCode === null) {
    const ended = once(server, 'exit')
    server.kill()
    await ended
  }
  assert.equal(dirname(dir), tempRoot)
  assert.match(basename(dir), /^quoteflow-orders-[A-Za-z0-9]{6}$/)
  await rm(dir, { recursive: true, force: true, maxRetries: 3 })
}
