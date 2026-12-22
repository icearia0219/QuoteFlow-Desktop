import assert from 'node:assert/strict'
import { withWorkspace } from './flow-fixture.mjs'

await withWorkspace(async ({ origin, page, open, button, state, dialog, narrow, shot }) => {
  const inquiry = '要一百个小号礼品盒白色的多少钱'
  const customer = dialog.getByLabel('归属客户')
  const body = dialog.getByLabel('消息正文')
  const intake = button('录入来信')
  const submit = button('确认录入')
  const screenFits = async (selector) => {
    await page.setViewportSize({ width: 360, height: 800 })
    await intake.waitFor()
    assert(await page.locator(selector).evaluate((el) => el.scrollWidth <= el.clientWidth + 1))
    const box = await intake.boundingBox()
    assert(box && box.x >= 0 && box.x + box.width <= 360)
    await page.setViewportSize({ width: 1360, height: 900 })
  }

  await open('chats', '会话工作台')
  await button('邀请客户').click()
  await page.getByLabel('会话客户').selectOption('c02')
  await button('创建会话').click()
  await page.getByRole('link', { name: '打开客户页' }).waitFor()
  const writes = []
  page.on('request', (request) => {
    if (request.method() !== 'POST') return
    const path = new URL(request.url()).pathname
    writes.push(path === '/api/messages' ? request.postDataJSON().action : path)
  })
  await screenFits('.desk-tools')
  await intake.click()
  assert.equal(await customer.inputValue(), '', 'the selected room cannot claim another customer’s text')
  await body.fill(inquiry)
  assert(await submit.isDisabled())
  await customer.selectOption('c01')
  await narrow()
  await submit.click()
  await page.locator('.inbox-text').filter({ hasText: inquiry }).waitFor()
  const first = (await state()).messages[0]
  assert.equal(first.customerId, 'c01')
  assert.equal(first.channel, 'wechat')
  assert(!first.connected && !first.roomId)
  assert.equal(page.url(), origin + '/#inbox/' + first.id)
  assert.deepEqual(writes, ['capture'])

  await open('customers/c02', '山野咖啡')
  await screenFits('.qfc-profile .qfc-heading')
  await intake.click()
  assert.equal(await customer.inputValue(), 'c02')
  assert(await customer.isDisabled())
  assert.equal(await body.inputValue(), '')
  await dialog.getByLabel('发件人或联系人').fill('林晓')
  assert.equal(await dialog.getByRole('button', { name: '木禾生活' }).count(), 0)
  await dialog.getByLabel('消息来源').selectOption('phone')
  await body.fill(inquiry)
  await narrow()
  await shot('manual-entry')
  await submit.click()
  await page.locator('.inbox-text').filter({ hasText: inquiry }).waitFor()
  const second = (await state()).messages[0]
  assert.equal(second.customerId, 'c02')
  assert.equal(second.channel, 'phone')
  assert.equal(page.url(), origin + '/#inbox/' + second.id)
  assert.deepEqual(writes, ['capture', 'capture'])
  await button('解析并核价').click()
  await page.locator('p.reply').filter({ hasText: '合计 520 元' }).waitFor()
  console.log('PASS  Manual intake, independent customer choice, fixed profile, explicit pricing and no send')
})
