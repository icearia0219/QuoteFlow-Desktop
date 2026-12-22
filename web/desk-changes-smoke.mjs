import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { withWorkspace } from './flow-fixture.mjs'

// End-to-end checks use only isolated incoming lab messages and local suggestions.
await withWorkspace(async ({ page, origin, open, button, state, shot }) => {
  const before = await state()
  async function inbound(text, newThread = true) {
    const response = await page.request.post(origin + '/api/wechat-lab', {
      headers: { Origin: origin, 'X-QuoteFlow-User': before.user.id },
      data: { action: 'wechat_receive', customerId: 'c01', text, newThread, externalId: randomUUID() },
    })
    if (!response.ok()) assert.fail(await response.text())
    return response.json()
  }
  const inspect = (m) => open('chats/' + m.threadId, '会话工作台')
  const diff = page.getByRole('region', { name: '本轮核对' })
  const rows = diff.getByRole('listitem')
  const reply = page.locator('.desk-suggestion p')
  const select = page.getByLabel('选择本次关联报价')
  const wait = { timeout: 12000 }
  const changed = await inbound(
    '纸袋改成3700个吧，盒子先不要了，价格还是按昨天的算吧。另外这周不用催我，下周三我联系你。'
  )
  await inspect(changed)
  await select.waitFor(wait)
  assert.equal(await diff.count(), 0)
  await select.selectOption('QT-1026')
  await diff.getByRole('heading', { name: '本次变更' }).waitFor(wait)
  assert.equal(await diff.getByRole('link', { name: 'QT-1026 · V1' }).getAttribute('href'), '#quote/QT-1026')
  assert.equal(await rows.count(), 2)
  const bag = rows.filter({ hasText: '牛皮纸袋' })
  assert.match(await bag.innerText(), /500 → 3,700 个/)
  assert.match(await bag.innerText(), /单价待核/)
  assert.match(await rows.filter({ hasText: '白色礼品盒（大号）' }).innerText(), /移除 200 个/)
  assert.doesNotMatch(await diff.innerText(), /¥/)
  assert.doesNotMatch(await reply.innerText(), /7,?400|2\.00|移除/)
  await diff.scrollIntoViewIfNeeded()
  await shot('desk-changes-unverified')

  const tier = await inbound('QT-1026 V1 纸袋改成300个，盒子先不要了。')
  await inspect(tier)
  await bag.getByText('阶梯价 ¥2.00 → ¥2.40').waitFor(wait)
  assert.equal(await select.count(), 0)
  assert.match(await bag.innerText(), /500 → 300 个/)
  assert.doesNotMatch(await reply.innerText(), /QT-1026|阶梯价/)
  await diff.scrollIntoViewIfNeeded()
  await shot('desk-changes-tier')

  const parts = [await inbound('礼盒'), await inbound('白色小号', false), await inbound('100 个', false)]
  const last = parts.at(-1)
  assert(parts.every((m) => m.threadId === last.threadId))
  await inspect(last)
  await reply.filter({ hasText: /520 元/ }).waitFor(wait)
  assert.equal(await rows.count(), 0)
  const summary = diff.locator('summary')
  await summary.click()
  const links = diff.getByRole('link')
  assert.equal(await links.count(), 3)
  for (const [i, m] of parts.entries()) {
    const line = links.nth(i)
    assert.equal(await line.getAttribute('href'), '#chats/' + m.threadId + '/' + m.id)
    assert.equal(await line.locator('time').getAttribute('datetime'), m.createdAt)
    assert.equal(await line.locator('span').innerText(), m.text)
  }
  await shot('desk-changes-sources')
  await page.setViewportSize({ width: 360, height: 800 })
  await button('客户与报价依据').click()
  await links.nth(1).waitFor()
  assert(await diff.evaluate((el) => el.scrollWidth <= el.clientWidth + 1))
  await links.nth(1).click()
  await page.getByText(/正在查看历史消息/).waitFor()
  const focus = page.locator('.chat-bubble[aria-pressed=true]')
  assert.equal(await focus.innerText(), parts[1].text)
  assert.equal(await page.getByLabel('模拟回复草稿').count(), 0)
  await page.setViewportSize({ width: 1360, height: 900 })
  await page.getByRole('link', { name: '查看最新消息' }).click()
  await summary.click()
  await links.last().click()
  await page.getByText(/正在查看历史消息/).waitFor()
  assert.equal(await focus.innerText(), last.text)
  assert.equal(await page.getByLabel('模拟回复草稿').count(), 0)
  const after = await state()
  assert.deepEqual(after.quotes, before.quotes)
  assert(after.messages.every((m) => m.status === 'open' && !m.reply && !m.delivery))
})
console.log(
  'PASS  Scoped quote changes, uncertain historical amount, tier pricing and ordered read-only source links'
)
