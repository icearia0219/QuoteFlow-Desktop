import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { withWorkspace } from './flow-fixture.mjs'

// Drive the real local worker, proposal handoff and quote editor. The lab only
// records inbound messages. No provider calls, outbound replies or fixture edits.
await withWorkspace(async ({ page, origin, state, button, open, shot }) => {
  const before = await state()
  const source = (s) => s.quotes.find((q) => q.id === 'QT-1026')
  const link = (name) => page.getByRole('link', { name, exact: true })
  const save = button('保存草稿')
  const facts = page.locator('.desk-facts')
  const original = '纸袋改成3700个吧，盒子先不要了，价格还是按昨天的算吧。另外这周不用催我，下周三我联系你。'
  const nextPost = (path) =>
    page.waitForResponse((r) => r.url() === origin + '/api/' + path && r.request().method() === 'POST')
  const unexpected = []
  page.on('request', (req) => {
    if (req.method() !== 'POST') return
    const path = new URL(req.url()).pathname
    if (
      path === '/api/channels' ||
      path === '/api/analyze' ||
      (path === '/api/wechat-lab' && req.postDataJSON().action !== 'wechat_receive')
    )
      unexpected.push(path)
  })

  async function receive(text) {
    await open('channels/wechat-lab', '微信客服模拟')
    await page.getByLabel('模拟客户', { exact: true }).selectOption('c01')
    await page.getByLabel('新开模拟会话').check()
    await page.getByLabel('模拟客户消息').fill(text)
    const inbound = nextPost('wechat-lab')
    await button('模拟客户来信').click()
    const m = await (await inbound).json()
    assert(m.threadId && m.id)
    assert.equal(m.text, text)
    await page.waitForURL(origin + '/#inbox/' + m.id)
    await link('在会话中查看建议').click()
    await page.waitForURL((url) => url.hash === '#chats/' + m.id || url.hash === '#chats/' + m.threadId)
    await page.locator('.desk-dialog .chat-bubble').filter({ hasText: text }).waitFor()
    return m
  }
  async function prepare(m, action) {
    await button(action).waitFor({ timeout: 12000 })
    const pending = nextPost('workbench/quote')
    await button(action).click()
    const response = await pending
    assert.equal(response.status(), 200, await response.text())
    const handoff = await response.json()
    assert.equal(handoff.deskRoom, m.threadId)
    assert.equal(handoff.res.messageId, m.id)
    assert.equal(handoff.res.engine, 'local')
    assert.equal(handoff.message, m.text)
    assert(handoff.res.traceId)
    await page.waitForURL(/#new\/inquiry$/)
    await save.waitFor()
    await page.locator('.editor .bubble').filter({ hasText: m.text }).waitFor()
    await checkLinks(m)
    return handoff
  }
  async function checkLinks(m) {
    assert.equal(await link('来源消息').getAttribute('href'), '#inbox/' + m.id)
    assert.equal(await link('返回会话').getAttribute('href'), '#chats/' + m.threadId)
  }
  async function saveQuote(m, analysis) {
    const pending = nextPost('quotes')
    await save.click()
    const response = await pending
    assert.equal(response.status(), 200, await response.text())
    assert.equal(response.request().postDataJSON().sourceTraceId, analysis.res.traceId)
    const q = await response.json()
    await page.waitForURL(origin + '/#quote/' + q.id)
    await page.getByRole('heading', { name: '报价详情' }).waitFor()
    await checkLinks(m)
    const saved = (await state()).messages.find((row) => row.id === m.id)
    assert.equal(saved.quoteId, q.id)
    assert.equal(saved.version, q.version)
    assert.equal(saved.status, 'open')
    assert.equal(q.status, 'draft')
    await link('返回会话').click()
    await page.waitForURL(origin + '/#chats/' + m.threadId)
    await link('查看报价 ' + q.id + ' · V' + q.version).waitFor()
    return q
  }

  const m = await receive('牛皮纸袋500个，小号白色礼品盒100个，合计多少钱？')
  await button('核对并建报价').waitFor({ timeout: 12000 })
  assert.equal(await facts.locator('.desk-items strong').innerText(), '¥1,520.00')
  await shot('desk-quote-multiple')
  const initial = await prepare(m, '核对并建报价')
  assert.deepEqual((await state()).quotes, before.quotes)
  await shot('desk-quote-editor')
  const q = await saveQuote(m, initial)
  assert.equal(q.customerId, 'c01')
  assert.equal(q.total, 152000)
  assert.deepEqual(
    q.items.map((x) => [x.sku, x.qty, x.price]),
    [
      ['BG-01', 500, 200],
      ['BX-02', 100, 520],
    ]
  )
  const after = await state()
  assert.equal(after.quotes.length, before.quotes.length + 1)
  assert.deepEqual(source(after), source(before))

  async function revision(capture = false) {
    const m = await receive(original)
    const select = page.getByLabel('选择本次关联报价')
    await select.waitFor({ timeout: 12000 })
    await select.selectOption('QT-1026')
    await button('核对修订 · QT-1026').waitFor({ timeout: 12000 })
    // The demo's original quote was sent today. Yesterday's price is unknown.
    await facts.getByText(/查无同日报价/).waitFor()
    await facts.getByText(/等客户联系/).waitFor()
    assert.doesNotMatch(
      await page.locator('.desk-suggestion p').innerText(),
      /整行删除|最近一次成交价|7400|7,400/
    )
    if (capture) await shot('desk-quote-revision')
    const transfer = await prepare(m, '核对修订 · QT-1026')
    assert.equal(transfer.source.id, 'QT-1026')
    const { draft, priceLookups } = transfer.res
    assert.equal(draft.id, 'QT-1026')
    assert.deepEqual(
      draft.items.map((row) => [row.sku, row.qty]),
      [['BG-01', 3700]]
    )
    assert(draft.awaitCustomer)
    const day = new Date(m.createdAt.slice(0, 10) + 'T00:00:00Z')
    const shifted = (days) => new Date(day.getTime() + days * 86400000).toISOString().slice(0, 10)
    assert.equal(draft.followUp, shifted(9 - ((day.getUTCDay() + 6) % 7)))
    assert.equal(priceLookups[0].date, shifted(-1))
    assert.equal(priceLookups[0].status, 'missing')
    assert(draft.questions.some((text) => text.includes('待核价')))
    await page
      .getByRole('region', { name: '价格核对' })
      .getByText(/未查到当天报价/)
      .waitFor()
    return { m, transfer }
  }

  // Hold the user's Save request just long enough for the next inbound write
  // to win the race. Only timing is controlled, both API responses are real.
  const first = await revision(true)
  let changed
  await page.route(
    origin + '/api/quotes',
    async (route) => {
      const incoming = await page.request.post(origin + '/api/wechat-lab', {
        headers: { Origin: origin, 'X-QuoteFlow-User': before.user.id },
        data: {
          action: 'wechat_receive',
          customerId: 'c01',
          text: '纸袋改成3800个吧',
          externalId: randomUUID(),
        },
      })
      changed = await incoming.json()
      await route.continue()
    },
    { times: 1 }
  )
  const attempt = nextPost('quotes')
  await save.click()
  const blocked = await attempt
  assert.equal(changed.threadId, first.m.threadId)
  assert.equal(blocked.status(), 409, await blocked.text())
  await page.locator('.inquiry-conflict').waitFor()
  assert(await save.isDisabled())
  assert.deepEqual((await state()).quotes, after.quotes)
  await shot('desk-quote-stale')

  const second = await revision()
  const updated = await saveQuote(second.m, second.transfer)
  assert.equal(updated.id, 'QT-1026')
  assert.equal(updated.version, source(before).version + 1)
  assert(updated.questions.some((text) => text.includes('待核价')))
  const final = await state()
  assert.equal(final.quotes.length, after.quotes.length)
  assert.deepEqual(
    final.quotes.find((row) => row.id === q.id),
    q
  )
  assert(final.messages.every((row) => row.status === 'open' && !row.delivery && !row.reply))
  assert.deepEqual(unexpected, [])
})
console.log(
  'PASS · desk to multi-product draft, source links, historical price review and stale revision rejection'
)
