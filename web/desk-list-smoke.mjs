import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { withWorkspace } from './flow-fixture.mjs'

// Seed the fixture via the same local simulator as the UI. No customer-facing service is connected.
await withWorkspace(async ({ page, origin, button, open, state, shot }) => {
  const actor = (await state()).user.id
  const receive = async (customerId, text, newThread = false) => {
    const response = await page.request.post(origin + '/api/wechat-lab', {
      headers: { Origin: origin, 'X-QuoteFlow-User': actor },
      data: { action: 'wechat_receive', customerId, text, newThread, externalId: randomUUID() },
    })
    if (!response.ok()) assert.fail(await response.text())
    return response.json()
  }
  const board = async () => (await page.request.get(origin + '/api/workbench')).json()
  const rows = page.locator('.desk-list a')
  const search = page.getByLabel('搜索会话')
  const panel = page.locator('.desk-dialog')
  const draft = page.getByLabel('模拟回复草稿')
  const number = async (name, count) =>
    button(name)
      .locator('span')
      .filter({ hasText: new RegExp('^' + count + '$') })
      .waitFor()
  const go = async (route) =>
    page.evaluate((route) => {
      location.hash = route
    }, route)
  const first = await receive('c01', '冬季市集的纸袋想了解一下', true)
  await open('chats', '会话工作台')
  await number('未读', 1)
  assert.equal(await panel.count(), 0, 'a bare browser route should not read even a single conversation')
  await open('inbox', '消息中心')
  for (let i = 1; i < 9; i++) await receive('c01', '补充信息 ' + i + '，本周需要牛皮纸袋。')
  const latest = await receive('c01', '牛皮纸袋 500 个多少钱？')
  const human = await receive('c02', '我要真人客服，不要让机器人回复。', true)
  const other = await receive('c03', '小号白色礼品盒 100 个怎么卖？', true)
  assert.equal(first.threadId, latest.threadId)

  await open('chats', '会话工作台')
  await number('全部', 3)
  await number('未读', 3)
  assert.equal(await panel.count(), 0)
  assert.equal(await rows.count(), 3)
  await button('待人工').click()
  await rows.filter({ hasText: '周泽' }).waitFor()
  await button('全部').click()
  await page.keyboard.press('/')
  assert(await search.evaluate((el) => el === document.activeElement))
  await search.fill('QT-1026')
  await page.getByText('没有符合条件的会话').waitFor()
  assert.equal(await panel.count(), 0, 'a customer-wide quote must not match an unrelated thread')
  await button('清除筛选').click()
  await search.fill('冬季市集')
  assert.equal(await rows.count(), 1)
  await search.press('Enter')
  await panel.getByText(/正在查看历史消息/).waitFor()
  const highlighted = panel.locator('.chat-bubble[aria-pressed=true]')
  assert.equal(await highlighted.innerText(), first.text)
  assert(
    await highlighted.evaluate((el) => {
      const parent = el.closest('.chat-feed').getBoundingClientRect(),
        child = el.getBoundingClientRect()
      return parent.top <= child.top && child.bottom <= parent.bottom
    })
  )
  assert.equal(await draft.count(), 0)
  await search.fill('')
  await shot('desk-list-history')
  await go('chats/' + first.id)
  await panel.getByText(/正在查看历史消息/).waitFor()
  assert.equal(await draft.count(), 0, 'legacy message links must not silently switch to the latest message')
  await go('chats/' + first.threadId + '/' + other.id)
  await panel.getByText(/原消息不存在/).waitFor()
  assert.equal(await draft.count(), 0)
  await go('chats/missing-room')
  await page.getByText('会话不存在或已无权访问').waitFor()
  assert.equal(await panel.count(), 0)
  assert.equal(Object.values((await board()).threads).filter((t) => t.unread).length, 3)

  await page.setViewportSize({ width: 360, height: 800 })
  await rows.filter({ hasText: '周泽' }).click()
  await button('返回会话列表').click()
  await rows.first().waitFor()
  await page.waitForTimeout(450)
  assert((await board()).threads[human.threadId].unread, 'hidden messages must stay unread')
  await shot('desk-list-narrow')
  await rows.filter({ hasText: '周泽' }).click()
  await panel.getByText(/客户要求真人接待/).waitFor()
  await page.setViewportSize({ width: 1360, height: 900 })
  await number('未读', 2)
  await page.keyboard.press('j')
  await panel.locator('h2').filter({ hasText: '林晓' }).waitFor()
  await page.keyboard.press('k')
  await panel.locator('h2').filter({ hasText: '周泽' }).waitFor()
  await rows.filter({ hasText: '陈静' }).click()
  await panel.locator('.desk-suggestion p').filter({ hasText: '520' }).waitFor({ timeout: 12000 })
  await number('未读', 1)
  await button('采纳到草稿').click()
  await page.getByText('个人草稿已保存').waitFor()
  await number('有草稿', 1)
  await shot('desk-list')
  await button('有草稿').click()
  assert.equal(await rows.count(), 1)
  await button('全部').click()
  await rows.filter({ hasText: '林晓' }).click()
  await panel.getByText(latest.text, { exact: true }).waitFor()
  assert.equal(await draft.inputValue(), '')
  await number('未读', 0)
  // Enter a simulator conversation through its current message and stay on the
  // same screen while the customer changes the quantity. A later visit to
  // that URL must show the original message in read-only mode.
  await go('chats/' + other.id)
  await panel.locator('.desk-suggestion p').filter({ hasText: '520' }).waitFor()
  const revision = await receive('c03', '改成200个吧')
  assert.equal(revision.threadId, other.threadId)
  await panel.locator('.desk-suggestion p').filter({ hasText: '900' }).waitFor({ timeout: 12000 })
  assert.equal(await highlighted.innerText(), revision.text)
  assert.match(await draft.inputValue(), /520/)
  await page.reload()
  await panel.getByText(/正在查看历史消息/).waitFor()
  assert.equal(await highlighted.innerText(), other.text)
  assert.equal(await draft.count(), 0)
  await page.getByRole('link', { name: '查看最新消息' }).click()
  await panel.locator('.desk-suggestion p').filter({ hasText: '900' }).waitFor()
  assert((await state()).messages.every((m) => m.status === 'open'))
  console.log(
    'PASS  Room filters, search, historical targets, visibility, read receipts and private draft isolation'
  )
})
