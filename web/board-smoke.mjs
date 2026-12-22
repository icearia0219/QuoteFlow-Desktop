import assert from 'node:assert/strict'
import { withWorkspace } from './flow-fixture.mjs'

await withWorkspace(async ({ page, open, button, state, shot }) => {
  await open('board', '商机看板')
  const { quotes, today } = await state()
  const stages = ['draft', 'pending', 'approved', 'sent']
  const active = quotes.filter((q) => stages.includes(q.status))
  const search = page.getByRole('searchbox', { name: '搜索商机' })
  const sort = page.getByLabel('商机排序', { exact: true })
  const cards = page.locator('.qfb-card')
  const link = (q) => '#quote/' + q.id
  const hrefs = (locator) => locator.evaluateAll((els) => els.map((el) => el.getAttribute('href')))

  async function checkQuotes(expected) {
    await page.waitForFunction((n) => document.querySelectorAll('.qfb-card').length === n, expected.length)
    assert.deepEqual((await hrefs(cards)).sort(), expected.map(link).sort())
    const fen = expected.reduce((sum, q) => sum + q.total, 0)
    const amount = '¥' + (fen / 100).toLocaleString('zh-CN', { maximumFractionDigits: 2 })
    assert.equal((await page.locator('[data-board-total]').innerText()).replace(/\s/g, ''), amount)
  }

  await checkQuotes(active)
  for (const stage of stages) {
    const expected = active.filter((q) => q.status === stage)
    const lane = page.locator('[data-stage="' + stage + '"] .qfb-card')
    assert.deepEqual((await hrefs(lane)).sort(), expected.map(link).sort())
  }
  for (const [width, height] of [
    [1360, 900],
    [1024, 768],
    [390, 844],
    [320, 720],
  ]) {
    await page.setViewportSize({ width, height })
    // Let the workspace gutter finish its responsive transition.
    await page.waitForTimeout(280)
    const fits = await cards.evaluateAll((els) => {
      const root = document.documentElement
      return (
        root.scrollWidth <= root.clientWidth + 1 &&
        els.every((el) => {
          const rect = el.getBoundingClientRect()
          return rect.width > 0 && rect.left >= -1 && rect.right <= root.clientWidth + 1
        })
      )
    })
    assert(fits, 'Board extends beyond viewport at width ' + width)
    if (width === 1360) await shot('board')
    if (width === 390) await shot('board-mobile')
  }
  for (const [label, status] of [
    ['已成交', 'won'],
    ['未成交', 'lost'],
  ]) {
    await button(label).click()
    await checkQuotes(quotes.filter((q) => q.status === status))
  }
  await button('进行中').click()
  await checkQuotes(active)
  console.log('PASS  Board stages, quote totals, closed deals and responsive layouts')

  await page.setViewportSize({ width: 1360, height: 900 })
  await button('今日跟进').click()
  await checkQuotes(active.filter((q) => q.followUp === today && !q.awaitCustomer))
  await button('已逾期').click()
  await checkQuotes(active.filter((q) => q.followUp && q.followUp < today && !q.awaitCustomer))
  await button('已逾期').click()
  await checkQuotes(active)
  const sent = active.filter((q) => q.status === 'sent')
  assert(sent.length > 1, 'Need multiple sent quotes to exercise sorting')
  const target = sent[0]
  await search.fill(target.id)
  await checkQuotes([target])
  await search.fill('QT-no-matching-quote')
  await checkQuotes([])
  await button('清除筛选').click()
  await checkQuotes(active)
  assert.equal(await search.inputValue(), '')
  await sort.selectOption('amount')
  const ordered = sent.toSorted((a, b) => b.total - a.total)
  assert.deepEqual(await hrefs(page.locator('[data-stage="sent"] .qfb-card')), ordered.map(link))
  await search.fill(target.items[0].sku.toLowerCase())
  await checkQuotes(active.filter((q) => q.items.some((it) => it.sku === target.items[0].sku)))
  await search.fill(target.id)
  await page.locator('.qfb-card[href="' + link(target) + '"]').click()
  await page.getByRole('heading', { name: '报价详情', exact: true }).waitFor()
  assert.equal(new URL(page.url()).hash, link(target))
  console.log('PASS  Board follow-up filters, search, empty results, reset, amount sort and quote navigation')

  await page.locator('.followlink').click()
  await page.getByRole('dialog').getByRole('checkbox').check()
  await button('确认调整跟进').click()
  await page.getByText('等待客户主动联系，仅作内部提醒', { exact: true }).waitFor()
  await button('返回商机看板').click()
  await checkQuotes([target])
  assert.equal(await search.inputValue(), target.id)
  assert.equal(await sort.inputValue(), 'amount')
  await button('清除筛选').click()
  await button('等客户联系').click()
  await checkQuotes([target])
  assert.match(await cards.first().innerText(), /等客户联系/)
  await button('今日跟进').click()
  await checkQuotes(active.filter((q) => q.followUp === today && q.id !== target.id && !q.awaitCustomer))
  await page.setViewportSize({ width: 390, height: 844 })
  await button('已逾期').click()
  await page.getByText('跟进逾期 1 天').first().waitFor()
  assert((await cards.first().boundingBox()).y < 480, 'Empty stages should not hide the first mobile match')
  console.log(
    'PASS  Board return preserves search and sort, protected follow-up excluded, mobile results visible'
  )
})
