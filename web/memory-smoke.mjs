// Run against a built app. All messages and replies stay in the fixture's isolated simulator.
import assert from 'node:assert/strict'
import { withWorkspace } from './flow-fixture.mjs'

await withWorkspace(async ({ page, button, open, state, shot }) => {
  const initial = await state()
  const candidate = (label) => page.locator('.qf-pref').filter({ hasText: label })
  const total = candidate('先报总价，再列单价')
  const delivery = candidate('报价注明交期')
  const draft = page.getByLabel('模拟回复草稿')
  const suggestion = page.locator('.desk-suggestion p')
  const noMemory = page.getByText('还没有记住的偏好')
  const receipt = page.getByRole('log').locator('.outgoing .chat-bubble')
  const ask = async (customer, text) => {
    await open('channels/wechat-lab', '微信客服模拟')
    await page.getByLabel('模拟客户', { exact: true }).selectOption(customer)
    await page.getByLabel('新开模拟会话').check()
    await page.getByLabel('模拟客户消息').fill(text)
    await button('模拟客户来信').click()
    await page.waitForURL(/#inbox\/MSG-/)
    await page.getByRole('link', { name: '在会话中查看建议' }).click()
    await page.getByRole('log').getByText(text, { exact: true }).waitFor()
    await suggestion.waitFor()
    assert.equal(await receipt.count(), 0)
    return suggestion.innerText()
  }

  // A direct instruction applies to this reply. Remembering it requires a separate decision.
  const first = '100个小号白色礼品盒多少钱？以后报价先说总价，再说单价。'
  const reply = await ask('c01', first)
  assert.match(reply, /合计 520 元，单价 5\.20 元/)
  await total.getByText('待确认').waitFor()
  await total.getByText('查看原话').click()
  await total.getByText(first).waitFor()
  await button('采纳到草稿').click()
  await page.getByText('个人草稿已保存').waitFor()
  assert.equal(await draft.inputValue(), reply)
  assert.equal(await receipt.count(), 0)
  await total.getByText('待确认').waitFor()
  await shot('memory-review')

  await button('记住偏好').click()
  await total.getByText('已确认').waitFor()
  await button('重新核价').click()
  await suggestion.waitFor()
  assert.equal(await draft.inputValue(), reply, 'reviewing a preference must retain the personal draft')
  assert.equal((await state()).messages[0].status, 'open')
  await button('采纳到草稿').click()
  const [savedResponse] = await Promise.all([
    page.waitForResponse((r) => r.url().endsWith('/api/messages') && r.request().method() === 'POST'),
    button('保存到模拟会话并核对').click(),
  ])
  if (!savedResponse.ok()) assert.fail(await savedResponse.text())
  const submit = button('确认模拟回复并保存')
  await submit.waitFor()
  assert(await submit.isDisabled())
  assert.equal(await receipt.count(), 0)
  await page.getByLabel('确认模拟回复', { exact: true }).check()
  assert.equal(await page.locator('.desk-preview p').innerText(), reply)
  await submit.click()
  await receipt.waitFor()
  assert.equal(await receipt.innerText(), reply)
  const sent = (await state()).messages[0]
  assert.equal(sent.delivery, 'simulated')
  assert.equal(sent.reply, reply)

  // Verify cross-thread recall, ignoring a second preference and customer isolation.
  const inquiry = '200个小号白色礼品盒多少钱？'
  const next = await ask('c01', inquiry + '以后请备注交期。')
  assert.match(next, /合计 900 元，单价 4\.50 元/)
  assert.match(next, /交期|交货时间/)
  await delivery.getByRole('button', { name: '忽略' }).click()
  await delivery.waitFor({ state: 'detached' })
  await total.getByText('已确认').waitFor()
  const other = await ask('c02', inquiry)
  assert.match(other, /单价 4\.50 元，合计 900 元/)
  await noMemory.waitFor()
  const retained = await ask('c01', inquiry)
  assert.match(retained, /合计 900 元，单价 4\.50 元/)
  assert.doesNotMatch(retained, /交期|交货时间/)
  await total.getByText('已确认').waitFor()
  assert.equal(await delivery.count(), 0)
  await shot('memory-recall')

  // Forgetting in customer management must also affect new conversations after reload.
  await page.getByRole('link', { name: '管理', exact: true }).click()
  await button('客户记忆').click()
  await total.getByText('已确认').waitFor()
  page.once('dialog', (dialog) => dialog.accept())
  await button('忘记').click()
  await noMemory.waitFor()
  await page.reload()
  await noMemory.waitFor()
  const reset = await ask('c01', inquiry)
  assert.match(reset, /单价 4\.50 元，合计 900 元/)
  await noMemory.waitFor()
  const final = await state()
  assert.deepEqual(final.quotes, initial.quotes)
  assert.equal(final.messages.find((m) => m.id === sent.id).reply, reply)
  const created = final.messages.slice(0, final.messages.length - (initial.messages?.length || 0))
  assert.equal(created.length, 5)
  assert.equal(new Set(created.map((m) => m.threadId)).size, 5)
  assert.equal(created.filter((m) => m.delivery).length, 1)
})
console.log(
  'PASS · source review, personal draft, confirmed simulated reply, scoped recall, ignore and forget'
)
