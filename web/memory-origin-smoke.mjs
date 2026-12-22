// Keep the customer's words in the local simulator. Opening a memory must
// never mark a newer inquiry as handled, send a reply or switch customers.
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { withWorkspace } from './flow-fixture.mjs'

await withWorkspace(async ({ page, origin, state, button, shot, narrow }) => {
  const initial = await state()
  const receive = async (customerId, text, newThread = false) => {
    const res = await page.request.post(origin + '/api/wechat-lab', {
      headers: { Origin: origin, 'X-QuoteFlow-User': initial.user.id },
      data: { action: 'wechat_receive', customerId, text, newThread, externalId: randomUUID() },
    })
    if (!res.ok()) assert.fail(await res.text())
    return res.json()
  }
  // Identical wording in a separate chat must never resolve by a text match.
  const previous = await receive('c01', '100个多少钱？以后报价先说总价，再说单价。', true)
  const intro = await receive('c01', '秋季门店要一批小号白色礼盒。', true)
  const source = await receive('c01', previous.text)
  const latest = await receive('c01', '交期也请标在报价单上。')
  const unrelated = await receive('c02', '山野咖啡的交期能提前吗？', true)
  assert.notEqual(previous.threadId, source.threadId)
  assert.equal(intro.threadId, source.threadId)
  assert.equal(source.threadId, latest.threadId)

  const unexpected = []
  page.on('request', (r) => {
    if (r.method() !== 'POST') return
    const path = new URL(r.url()).pathname
    if (['/api/chats', '/api/channels', '/api/wechat-lab', '/api/messages', '/api/workbench'].includes(path))
      unexpected.push([path, r.postDataJSON().action])
  })
  const assertUnread = async () => {
    const { threads } = await (await page.request.get(origin + '/api/workbench')).json()
    assert.equal(threads[source.threadId].latest, latest.id)
    assert(threads[source.threadId].unread, 'viewing a memory should not mark the latest message read')
    assert(threads[previous.threadId].unread)
    assert(threads[unrelated.threadId].unread)
  }
  const manualRecord = async () => {
    const res = await page.request.get(origin + '/api/preferences?customerId=c01')
    const { items } = await res.json()
    const record = items.find((p) => p.label === '报价注明交期')
    assert.equal(record.scope, '该客户全部会话')
    assert.equal(record.status, 'confirmed')
    assert(!record.messageId, 'manually adding a source must not change the preference scope')
    return record
  }
  const memoryPage = origin + '/#customers/c01/memory'
  const rows = page.locator('.qfc-profile .qf-pref')
  const total = rows.filter({ hasText: '先报总价，再列单价' })
  const manual = rows.filter({ hasText: '报价注明交期' })
  const jump = (row) => row.getByRole('link', { name: '定位原话', exact: true })
  const hash = (m) => '#chats/' + m.threadId + '/' + m.id + '/memory'
  const panel = page.locator('.desk-dialog')
  const back = panel.getByRole('link', { name: '返回客户记忆', exact: true })
  const memoryTab = page.getByRole('button', { name: '客户记忆', pressed: true, exact: true })
  async function checkOrigin(m) {
    await page.waitForURL(origin + '/' + hash(m))
    await back.waitFor()
    await panel.getByText(/记忆来源.*只读/).waitFor()
    await panel.getByText('已定位', { exact: true }).waitFor()
    const selected = panel.locator('.chat-bubble[aria-pressed=true]')
    assert.equal(await selected.getAttribute('data-message-id'), m.id)
    assert.equal(await selected.innerText(), m.text)
    assert(
      await selected.evaluate((el) => {
        const parent = el.closest('.chat-feed').getBoundingClientRect()
        const child = el.getBoundingClientRect()
        return parent.top <= child.top && child.bottom <= parent.bottom
      }),
      'selected message is outside the visible history'
    )
    for (const message of [intro, source, latest])
      await panel.getByText(message.text, { exact: true }).waitFor()
    assert.equal(await panel.getByText(unrelated.text, { exact: true }).count(), 0)
    assert.equal(await panel.getByLabel('模拟回复草稿').count(), 0)
    assert.equal(await button('忘记').count(), 0, 'the read-only inspector should not offer memory changes')
    // Allow the normal 300 ms visibility timer to elapse even on a fast host.
    if (m.id === latest.id) await page.waitForTimeout(450)
    await narrow()
    await assertUnread()
  }
  async function returnToMemories() {
    await back.click()
    await page.waitForURL(memoryPage)
    await memoryTab.waitFor()
    await total.getByText('已确认').waitFor()
  }

  await assertUnread()
  await page.goto(memoryPage)
  await page.reload()
  await memoryTab.waitFor()
  await total.getByText('待确认').waitFor()
  assert.equal(await jump(total).getAttribute('href'), hash(source))
  await total.getByText('查看原话', { exact: true }).click()
  await total.getByText(source.text, { exact: true }).waitFor()
  await button('记住偏好').click()
  await total.getByText('已确认').waitFor()
  await jump(total).click()
  await checkOrigin(source)
  await shot('memory-source-chat')
  await page.reload()
  await checkOrigin(source)
  await returnToMemories()

  // A manual decision initially has no associated message. Only an explicit
  // choice from this customer's entries can supply the missing provenance.
  await page.getByLabel('选择客户偏好').selectOption({ label: '报价注明交期' })
  await button('确认添加').click()
  await manual.getByText(/手动添加/).waitFor()
  const created = await manualRecord()
  assert(!created.origin)
  assert.equal(await jump(manual).count(), 0)
  await manual.getByRole('button', { name: '关联原话', exact: true }).click()
  const picker = page.locator('.pref-picker')
  const search = picker.getByLabel('搜索客户来信')
  const candidates = picker.getByRole('button')
  await candidates.filter({ hasText: latest.text }).waitFor()
  assert(await button('确认关联').isDisabled())
  assert.equal(await candidates.filter({ hasText: unrelated.text }).count(), 0)
  await search.fill('山野咖啡')
  await picker.getByText('没有匹配的来信').waitFor()
  assert.equal(await candidates.filter({ hasText: unrelated.text }).count(), 0)
  await search.fill('交期')
  await candidates.filter({ hasText: latest.text }).click()
  await narrow()
  await shot('memory-source-picker')
  await page.setViewportSize({ width: 360, height: 800 })
  await button('确认关联').scrollIntoViewIfNeeded()
  await shot('memory-source-narrow')
  assert(await picker.evaluate((el) => el.scrollWidth <= el.clientWidth + 1))
  await page.setViewportSize({ width: 1360, height: 900 })
  await button('确认关联').click()
  await jump(manual).waitFor()
  await page.reload()
  await jump(manual).waitFor()
  assert.equal(await jump(manual).getAttribute('href'), hash(latest))
  assert.equal(await jump(total).getAttribute('href'), hash(source))
  const linked = await manualRecord()
  assert.equal(linked.id, created.id)
  assert.equal(linked.origin.id, latest.id)
  assert.equal(linked.source, latest.text)
  assert.equal(linked.origin.room, latest.threadId)
  await shot('memory-source-linked')
  await jump(manual).click()
  await checkOrigin(latest)
  await returnToMemories()
  page.once('dialog', (dialog) => dialog.accept())
  await manual.getByRole('button', { name: '解除关联', exact: true }).click()
  await jump(manual).waitFor({ state: 'detached' })
  await page.reload()
  await manual.getByRole('button', { name: '关联原话', exact: true }).waitFor()
  assert.equal(await jump(manual).count(), 0)
  assert.equal(await jump(total).getAttribute('href'), hash(source))
  const unlinked = await manualRecord()
  assert.equal(unlinked.id, created.id)
  assert(!unlinked.origin && !unlinked.source)
  await assertUnread()
  const final = await state()
  assert.deepEqual(final.quotes, initial.quotes)
  assert(final.messages.every((m) => m.status === 'open' && !m.reply && !m.delivery))
  assert.deepEqual(unexpected, [])
})
console.log(
  'PASS · memory source navigation, read-only context, scoped manual linking, persistence and unlink'
)
