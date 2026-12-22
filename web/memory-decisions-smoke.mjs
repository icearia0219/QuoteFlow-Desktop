import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { withWorkspace } from './flow-fixture.mjs'

await withWorkspace(async ({ origin, page, button, state, narrow, shot }) => {
  const initial = await state()
  const total = '先报总价，再列单价'
  const unit = '先报单价，再列总价'
  const compare = page.getByRole('group', { name: '偏好对照' })
  const rows = page.locator('.qfc-profile .qf-pref')
  const receive = async (customerId, text) => {
    const result = await page.request.post(origin + '/api/wechat-lab', {
      headers: { Origin: origin, 'X-QuoteFlow-User': initial.user.id },
      data: { action: 'wechat_receive', newThread: true, customerId, text, externalId: randomUUID() },
    })
    if (!result.ok()) assert.fail(await result.text())
    return result.json()
  }
  const items = async (customer) =>
    (await (await page.request.get(origin + '/api/preferences?customerId=' + customer)).json()).items
  const open = async (customer) => {
    await page.goto(origin + '/#customers/' + customer + '/memory')
    await page.reload()
    await page.getByRole('button', { name: '客户记忆', pressed: true }).waitFor()
  }
  const target = (m) => '#chats/' + m.threadId + '/' + m.id + '/memory'
  const evidence = async (first, second) => {
    await compare.waitFor()
    for (const [m, label] of [
      [first, '查看旧原话'],
      [second, '查看新原话'],
    ]) {
      await compare.getByText(m.text, { exact: true }).waitFor()
      assert.equal(await compare.getByRole('link', { name: label }).getAttribute('href'), target(m))
    }
  }
  const old = await receive('c01', '以后报价先说总价，再说单价，方便我核对预算。')
  await open('c01')
  await button('记住偏好').click()
  await rows.getByText('已确认').waitFor()
  const next = await receive('c01', '今后先报单价，再说合计，我们现在按件核算。')
  await open('c01')
  await evidence(old, next)
  await compare.getByRole('link', { name: '查看旧原话' }).click()
  await page.waitForURL(origin + '/' + target(old))
  await page.getByText(/记忆来源.*只读/).waitFor()
  assert.equal(await button('替换原偏好').count(), 0)
  await page.getByRole('link', { name: '返回客户记忆' }).click()
  await evidence(old, next)
  await page.getByLabel('记忆有效期').selectOption('30')
  await narrow()
  await shot('memory-compare')
  page.once('dialog', (d) => d.dismiss())
  await button('替换原偏好').click()
  await evidence(old, next)
  assert.equal((await items('c01'))[1].messageId, old.id)
  page.once('dialog', (d) => d.accept())
  await button('替换原偏好').click()
  await rows.getByText(/有效至 /).waitFor()
  await page.reload()
  await rows.getByText('替换记录').click()
  await button('撤销替换').waitFor()
  const current = await items('c01')
  assert.equal(current.length, 1)
  assert.equal(current[0].label, unit)
  assert.match(current[0].expiresOn, /^\d{4}-\d{2}-\d{2}$/)
  assert.equal(current[0].prior.origin.id, old.id)
  await shot('memory-undo')
  page.once('dialog', (d) => d.accept())
  await button('撤销替换').click()
  await page.getByText('已恢复原偏好').waitFor()
  await page.reload()
  await rows.getByText('已确认').waitFor()
  assert.equal(await rows.count(), 1)
  assert.equal((await items('c01'))[0].label, total)
  await receive('c01', '以后先写单价。')
  await open('c01')
  await button('保留原偏好').click()
  await compare.waitFor({ state: 'detached' })
  assert.equal((await items('c01'))[0].messageId, old.id)

  // A conflicting personal request can never replace the general customer rule.
  await open('c02')
  await page.getByLabel('选择客户偏好').selectOption({ label: total })
  await button('确认添加').click()
  await rows.getByText('已确认').waitFor()
  const local = await receive('c02', '以后请先写单价，我方便核对。')
  await open('c02')
  await compare.getByText('手动添加', { exact: true }).waitFor()
  assert.equal(await button('替换原偏好').count(), 0)
  page.once('dialog', (d) => d.accept())
  await button('仅此范围采用').click()
  await compare.waitFor({ state: 'detached' })
  const scoped = await items('c02')
  assert.equal(scoped.length, 2)
  assert.equal(scoped.find((p) => p.messageId === local.id).label, unit)
  assert.equal(scoped.find((p) => !p.messageId).label, total)
  const after = await state()
  assert.deepEqual(after.quotes, initial.quotes)
  assert(
    after.messages.slice(0, 4).every((m) => !m.delivery && !m.reply),
    'memory decision sent a message or changed the private draft'
  )
})
console.log('PASS · compare both sources, retain or replace, restore after reload and scoped override')
