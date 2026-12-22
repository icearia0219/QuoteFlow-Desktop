// Run after building the application. flow-fixture uses isolated demo data.
import assert from 'node:assert/strict'
import { withWorkspace } from './flow-fixture.mjs'

await withWorkspace(async ({ page, button, open, state, narrow, shot }) => {
  const existing = await state()
  const latest = (s) => s.quotes.find((q) => q.id === 'QT-1026')
  const text = '另外报一单，牛皮纸袋 500 个。小号白礼盒 100 个和 200 个分别算一下。'
  const options = page.getByRole('group', { name: '备选方案' })

  await page.getByLabel('客户询价', { exact: true }).fill(text)
  await button('解析询价').click()
  await options.waitFor()
  assert.deepEqual(await options.locator('.qfo-total strong').allTextContents(), ['¥1,520.00', '¥1,900.00'])
  assert.equal(await button('保存草稿').count(), 0)
  assert.equal((await state()).quotes.length, existing.quotes.length)
  await shot('quote-options')
  await narrow()

  await page.getByRole('button', { name: /按方案 B\s*建草稿/ }).click()
  await button('保存草稿').waitFor()
  assert.equal((await state()).quotes.length, existing.quotes.length)
  await button('保存草稿').click()
  await page.waitForURL(/#quote\/QT-\d+$/)
  const after = await state()
  assert.deepEqual(latest(after), latest(existing))
  assert.equal(after.quotes.length, existing.quotes.length + 1)
  const draft = after.quotes.find((q) => page.url().endsWith('/' + q.id))
  assert.equal(draft.customerId, 'c01')
  assert.equal(draft.status, 'draft')
  assert.equal(draft.total, 190000)
  assert.deepEqual(
    draft.items.map(({ sku, qty, price }) => [sku, qty, price]),
    [
      ['BG-01', 500, 200],
      ['BX-02', 200, 450],
    ]
  )

  // A previous-price instruction must not silently use today’s catalog price.
  await open('new', '智能询价')
  await page.locator('.composer textarea').fill('小号礼盒 100 个和 200 个分别多少钱，沿用昨天单价')
  await button('解析询价').click()
  await page.locator('.qfo-notice').waitFor()
  assert.equal(await button('保存草稿').count(), 0)
  assert.doesNotMatch(await page.locator('.reply').innerText(), /元/)
  await button('调整原询价').click()
  await page.locator('.composer textarea').fill('小号礼盒100个和200个分别多少钱')
  await button('解析询价').click()
  await options.waitFor()
  assert.deepEqual(await options.locator('.qfo-total strong').allTextContents(), ['¥520.00', '¥900.00'])
  assert.deepEqual((await state()).quotes, after.quotes)

  // The chat inspector must hand the exact chosen rows to a new editor.
  await open('channels/wechat-lab', '微信客服模拟')
  await page.getByLabel('模拟客户', { exact: true }).selectOption('c01')
  await page.getByLabel('新开模拟会话').check()
  await page.getByLabel('模拟客户消息').fill(text)
  await button('模拟客户来信').click()
  await page.getByRole('link', { name: '在会话中查看建议' }).click()
  await options.waitFor({ timeout: 12000 })
  assert.deepEqual(await options.locator('.qfo-total strong').allTextContents(), ['¥1,520.00', '¥1,900.00'])
  await page.locator('.toast').waitFor({ state: 'hidden' })
  await shot('desk-options')
  await page.getByRole('button', { name: /按方案 A\s*建草稿/ }).click()
  await page.waitForURL(/#new\/option\/c01$/)
  await button('保存草稿').waitFor()
  assert.deepEqual((await state()).quotes, after.quotes)
  await button('保存草稿').click()
  await page.waitForURL(/#quote\/QT-\d+$/)
  const final = await state()
  const picked = final.quotes.find((q) => page.url().endsWith('/' + q.id))
  assert.equal(picked.customerId, 'c01')
  assert.equal(picked.total, 152000)
  assert.deepEqual(
    picked.items.map((item) => item.qty),
    [500, 100]
  )
  assert.equal(final.messages[0].status, 'open')
  assert.deepEqual(latest(final), latest(existing))
})
console.log('PASS · two independent price options, shared rows, draft selection, clarification and reprice')
