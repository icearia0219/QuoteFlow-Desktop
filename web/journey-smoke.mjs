// One real browser, one temporary demo workspace, one customer thread.
// Every write comes from a button in the application. API reads independently
// verify the displayed amounts, durable links and redacted technical records.
import assert from 'node:assert/strict'
import { mkdir, writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { withWorkspace } from './flow-fixture.mjs'

await withWorkspace(async ({ origin, root, page, open, button, state, dialog, shot }) => {
  const output = process.env.QF_TEST_SHOTS
  if (output) await mkdir(output, { recursive: true })
  const capture = async (name) => {
    if (!output) return
    await page.locator('.toast').waitFor({ state: 'hidden' })
    await shot('journey-' + name)
  }
  const api = origin + '/api/'
  const read = async (path) => {
    const res = await page.request.get(api + path)
    assert.equal(res.status(), 200, path)
    return res.json()
  }
  const traces = {}
  async function action(step, path, operation) {
    const [res] = await Promise.all([
      page.waitForResponse((r) => r.url() === api + path && r.request().method() === 'POST'),
      typeof operation === 'string' ? button(operation).click() : operation(),
    ])
    assert.equal(res.status(), 200, step + ' failed with ' + res.status())
    const trace = res.headers()['x-trace-id']
    assert.match(trace, /^[0-9a-f]{32}$/)
    traces[step] = trace
    if (path === 'analyze') return (await read('inquiries/' + trace)).res
    if (path === 'orders') return (await state()).orders[0]
    if (path === 'quotes') {
      const updated = await state()
      return updated.quotes.find((q) => q.id === updated.messages[0].quoteId)
    }
  }
  const start = await state()
  assert.equal(start.model, '')
  assert.equal(start.demo, true)
  assert.equal(start.orders.length, 0)
  const initial = (await read('stock/BX-02')).row
  assert.equal(initial.reserved, 0)
  const version = (await read('health')).version

  await open('inbox', '消息中心')
  await button('导入邮件').click()
  await action('preview', 'mail/preview', () =>
    page.getByLabel('选择 EML 文件').setInputFiles(join(root, 'docs', 'sample-inquiry.eml'))
  )
  await dialog.getByText('小号白色礼品盒询价', { exact: true }).waitFor()
  assert(!(await state()).messages?.length)
  await capture('01-preview')
  await button('选择客户').click()
  await dialog.getByRole('button', { name: '木禾生活' }).click()
  await action('capture', 'messages', '确认录入')
  await page.locator('.inbox-body h3').filter({ hasText: '小号白色礼品盒询价' }).waitFor()
  const msg = (await state()).messages[0]
  assert.deepEqual([msg.customerId, msg.channel, msg.traceId], ['c01', 'email', traces.capture])
  const result = await action('analyze', 'analyze', '解析并核价')
  assert.equal(result.engine, 'local')
  assert.equal(result.draft.total, 52000)
  assert.deepEqual(
    result.draft.items.map((i) => [i.sku, i.qty, i.price]),
    [['BX-02', 100, 520]]
  )
  const reply = page.locator('p.reply').filter({ hasText: '合计 520 元' })
  await reply.waitFor()
  assert.match(await reply.innerText(), /100 个小号白色礼品盒，单价 5\.20 元/)
  await capture('02-quote')
  await action('draftReply', 'messages', '存为回复草稿')
  const draft = await action('save', 'quotes', '保存草稿')
  await page.locator('.paper .total').filter({ hasText: '¥520.00' }).waitFor()
  assert.equal(draft.status, 'draft')
  const linked = (await state()).messages[0]
  assert.deepEqual(
    [linked.quoteId, linked.analysisId, linked.reply, linked.status],
    [draft.id, traces.analyze, result.reply, 'open']
  )
  console.log('PASS  Journey – sample EML, customer match, offline analysis, linked reply and quote drafts')

  for (const [name, actionName, status] of [
    ['submit', '提交审核', 'pending'],
    ['approve', '审核通过', 'approved'],
    ['sent', '标记已发送', 'sent'],
  ]) {
    await button(actionName).click()
    const confirm = button('确认' + actionName)
    await confirm.waitFor()
    if ((await confirm.isDisabled()) && name === 'approve') await dialog.getByRole('checkbox').check()
    const q = await action(name, 'quotes', '确认' + actionName)
    await dialog.waitFor({ state: 'hidden' })
    assert.deepEqual([q.id, q.status, q.total], [draft.id, status, 52000])
  }
  // The quote and the original message stay separate from fulfillment.
  // The demo marks a reply manually. No e-mail or payment service is called.
  await page.getByRole('link', { name: '来源消息' }).click()
  await page.waitForURL(origin + '/#inbox/' + msg.id)
  await page.reload()
  const source = page.locator('.inbox-origin a[href="#quote/' + draft.id + '"]')
  await source.waitFor()
  assert.equal(await page.getByLabel('回复草稿', { exact: true }).inputValue(), result.reply)
  await page.getByRole('checkbox', { name: /我已在原渠道/ }).check()
  await action('recordReply', 'messages', '登记已回复')
  await page.getByRole('heading', { name: '已登记回复' }).waitFor()
  await source.click()
  await button('转为订单').click()
  await dialog.getByLabel('定金后发货').check()
  await dialog.getByLabel('定金金额（元）').fill('156')
  const order = await action('reserve', 'orders', '确认转为订单')
  assert.deepEqual(
    [order.quoteId, order.total, order.paid, order.deposit, order.status],
    [draft.id, 52000, 0, 15600, 'reserved']
  )
  const stage = (text) => page.locator('.order-detail .order-stage').filter({ hasText: text }).waitFor()
  await stage('待收定金')
  assert(await button('登记发货').isDisabled())
  const held = (await read('stock/BX-02')).row
  assert.deepEqual([held.stock, held.reserved, held.available], [initial.stock, 100, initial.available - 100])
  console.log('PASS  Journey – demo review, manual sent status, reservation and deposit gate')

  const ar = () => page.locator('a[href="#receivables/' + order.id + '"]').click()
  await ar()
  const rows = page.locator('.ar-table tbody tr')
  const deposit = rows.filter({ hasText: '· 定金' })
  const tail = rows.filter({ hasText: '· 尾款' })
  await deposit.getByRole('button', { name: '设置约定' }).click()
  await dialog.getByLabel('定金日').fill(start.today)
  await dialog.getByLabel('尾款日').fill(start.today)
  await action('agreement', 'receivables', '保存约定')
  await deposit.getByText('今日应收').waitFor()
  await tail.getByText('今日应收').waitFor()
  assert.equal(await rows.count(), 2)
  await capture('03-payment-plan')
  const payment = async (row, name, amount, ref) => {
    await row.getByRole('button', { name: '登记收款' }).click()
    await dialog.getByLabel('本次到账金额（元）').fill(amount)
    await dialog.getByLabel('收款凭证号').fill(ref)
    await dialog.getByRole('checkbox').check()
    const saved = await action(name, 'orders', '确认到账')
    await dialog.waitFor({ state: 'hidden' })
    return saved
  }
  const part = await payment(deposit, 'deposit', '156.00', 'TEST-JOURNEY-01')
  assert.deepEqual([part.id, part.paid, part.status], [order.id, 15600, 'reserved'])
  await deposit.waitFor({ state: 'hidden' })
  await tail.getByText('¥364.00').waitFor()
  await tail.locator('a[href="#orders/' + order.id + '"]').click()
  await stage('待发货')
  await button('登记发货').click()
  await dialog.getByLabel('运单号或自提说明').fill('TEST-JOURNEY-DELIVERY')
  const shipped = await action('ship', 'orders', '确认发货')
  assert.equal(shipped.status, 'shipped')
  await stage('待收尾款')
  await ar()
  const paid = await payment(tail, 'balance', '364.00', 'TEST-JOURNEY-02')
  assert.deepEqual([paid.id, paid.status, paid.paid, paid.total], [order.id, 'completed', 52000, 52000])
  await page.getByText(/该订单暂无未收款项/).waitFor()
  assert.deepEqual((await read('receivables')).rows, [])
  console.log(
    'PASS  Journey – dated installments, deposit, shipment and full settlement clear open receivables'
  )

  await open('stock/BX-02', '商品库存')
  const lines = page.locator('.stock-movement')
  await lines.filter({ hasText: '发货出库' }).waitFor()
  const stock = await read('stock/BX-02')
  assert.equal(await lines.count(), 2)
  assert.deepEqual(
    [stock.row.stock, stock.row.reserved, stock.row.available],
    [initial.stock - 100, 0, initial.available - 100]
  )
  for (const [name, movement] of [
    ['reserve', '订单预占'],
    ['ship', '发货出库'],
  ]) {
    const record = stock.items.find((item) => item.action === name)
    assert.deepEqual([record.orderId, record.traceId], [order.id, traces[name]])
    const line = lines.filter({ hasText: movement })
    await line.locator('a[href="#orders/' + order.id + '"]').waitFor()
    await line.locator('a[href="#logs/' + traces[name] + '"]').waitFor()
  }
  await capture('04-stock')
  await open('inbox/' + msg.id, '消息中心')
  await page.reload()
  await source.waitFor()
  await page
    .locator('.inbox-origin a[href="#orders/' + order.id + '"]')
    .filter({ hasText: '关联订单' })
    .waitFor()
  await source.click()
  await page.getByRole('link', { name: '查看订单', exact: true }).first().click()
  await stage('已完成')
  assert.equal(new URL(page.url()).hash, '#orders/' + order.id)
  await capture('05-completed')
  const final = await state()
  assert.equal(final.messages.length, 1)
  assert.equal(final.messages[0].status, 'replied')
  assert.equal(final.quotes.find((q) => q.id === draft.id).status, 'won')
  assert.deepEqual(
    final.orders[0].receipts.map((r) => r.amount),
    [15600, 36400]
  )
  assert.equal(final.orders.length, 1)
  const records = {}
  for (const [name, trace] of Object.entries(traces)) {
    const record = await read('traces/' + trace)
    assert.equal(record.status, 'success', name)
    assert.equal(record.modelCalls, 0, name)
    assert.doesNotMatch(JSON.stringify(record), /TEST-JOURNEY|lin@example\.com|要一百个小号礼品盒/)
    records[name] = record
  }
  assert.equal(records.capture.parentTraceId, traces.preview)
  assert.equal(records.analyze.messageId, msg.id)
  for (const name of ['reserve', 'agreement', 'deposit', 'ship', 'balance'])
    assert.equal(records[name].orderId, order.id)
  console.log('PASS  Journey – stock and message links survive reload, redacted traces, no model traffic')
  if (output)
    await writeFile(
      join(output, 'journey.json'),
      JSON.stringify(
        {
          version,
          fixture: 'sample-inquiry.eml',
          provider: 'local',
          messageId: msg.id,
          quoteId: draft.id,
          orderId: order.id,
          totalFen: paid.total,
          receiptsFen: paid.receipts.map((r) => r.amount),
          openBalanceFen: paid.total - paid.paid,
          stock: { sku: 'BX-02', before: initial.stock, held: held.reserved, after: stock.row.stock },
          status: paid.status,
          traces,
          records,
        },
        null,
        2
      ) + '\n'
    )
})
