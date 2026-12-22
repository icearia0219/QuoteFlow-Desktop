import assert from 'node:assert/strict'
import { withWorkspace } from './flow-fixture.mjs'

// Two independent browser sessions against the isolated server. No channel credentials or external traffic.
await withWorkspace(async ({ page, origin, open, button, state, shot }) => {
  const replies = []
  page.on('request', (request) => {
    if (request.url() !== origin + '/api/chats' || request.method() !== 'POST') return
    const command = request.postDataJSON()
    if (command.action === 'chat_reply') replies.push(command)
  })
  await open('chats', '会话工作台')
  await button('邀请客户').click()
  await page.getByLabel('会话客户').selectOption('c01')
  await button('创建会话').click()
  const invite = await page.getByRole('link', { name: '打开客户页' }).getAttribute('href')
  const ctx = await page
    .context()
    .browser()
    .newContext({ viewport: { width: 390, height: 780 } })
  try {
    await ctx.route('**/*', (route) =>
      new URL(route.request().url()).origin === origin ? route.continue() : route.abort()
    )
    const guest = await ctx.newPage()
    guest.setDefaultTimeout(10000)
    await guest.goto(origin + invite)
    assert.equal((await ctx.request.get(origin + '/api/state')).status(), 401)
    const guestBubbles = guest.locator('.chat-bubble')
    const staffBubbles = page.locator('.desk-dialog .chat-bubble')
    const checkConversation = async (expected) => {
      assert.deepEqual(await guestBubbles.allTextContents(), expected, 'guest history')
      assert.deepEqual(await staffBubbles.allTextContents(), expected, 'staff history')
    }
    const say = async (text) => {
      await guest.getByLabel('咨询内容').fill(text)
      await guest.getByRole('button', { name: '发送消息' }).click()
      await guest.getByRole('log').getByText(text, { exact: true }).waitFor()
      await button(text).waitFor()
    }
    const advice = page.locator('.desk-suggestion p')
    const draft = page.getByLabel('网页回复', { exact: true })
    const confirm = page.getByLabel('确认发给当前客户')
    const send = button('发送回复')
    const preview = page.locator('.desk-preview p')
    const saved = page.getByText('个人草稿已保存', { exact: true })
    const ask = '要一百个小号礼品盒白色的多少钱'
    const change = '改成200个吧'
    await say(ask)
    await button('接管会话').click()
    await advice.filter({ hasText: /520(?:\.00)?\s*元/ }).waitFor({ timeout: 12000 })
    const first = await advice.innerText()
    assert.match(first, /5\.20/)
    assert.equal(await page.locator('.desk-items strong').innerText(), '¥520.00')
    assert.equal(await draft.inputValue(), '')
    assert(await send.isDisabled())
    await checkConversation([ask])
    await shot('workbench-suggestion')
    await button('采纳到草稿').click()
    assert.equal(await draft.inputValue(), first)
    const custom = first + ' 需要的话我可以发您实物图。'
    await draft.fill(custom)
    await saved.waitFor()
    await page.reload()
    await saved.waitFor()
    assert.equal(await draft.inputValue(), custom)
    assert(await send.isDisabled())
    await confirm.check()
    assert.equal(await preview.innerText(), custom)
    assert(await send.isEnabled())
    await checkConversation([ask])
    assert.equal(replies.length, 0)

    // A new message makes both the old preview and the prior amount unsafe to send.
    await say(change)
    await page.getByText(/客户需求或报价依据已变化/).waitFor()
    assert.equal(await draft.inputValue(), custom)
    assert.equal(await preview.count(), 0)
    assert(!(await confirm.isChecked()))
    assert(await send.isDisabled())
    assert.equal(replies.length, 0)
    await advice.waitFor({ timeout: 12000 })
    await shot('workbench-reprice')
    const updated = await advice.innerText()
    assert.match(updated, /900(?:\.00)?\s*元/)
    assert.match(updated, /4\.50/)
    assert.doesNotMatch(updated, /520(?:\.00)?\s*元/)
    assert.equal(await page.locator('.desk-items strong').innerText(), '¥900.00')
    await page.setViewportSize({ width: 360, height: 800 })
    await button('查看依据').click()
    await page.locator('.desk-items strong').waitFor()
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    await button('关闭客户与报价依据').click()
    await shot('workbench-narrow')
    await page.setViewportSize({ width: 1360, height: 900 })
    await button('对比并更新').click()
    assert.equal(await draft.inputValue(), custom)
    await button('用新建议写稿').click()
    assert.equal(await draft.inputValue(), updated)
    await saved.waitFor()
    await page.getByText('查看替换前文字').click()
    await page.locator('.desk-stack details').getByText(custom, { exact: true }).waitFor()
    await page.getByText('查看替换前文字').click()
    assert(await send.isDisabled())
    await confirm.check()
    assert.equal(await preview.innerText(), updated)
    assert.equal(replies.length, 0)
    await checkConversation([ask, change])
    await shot('workbench-review')
    await send.click()
    await guest.getByText(updated, { exact: true }).waitFor()
    await guest.reload()
    await guest.getByText(updated, { exact: true }).waitFor()
    await page.locator('.desk-dialog .outgoing').getByText(updated, { exact: true }).waitFor()
    await checkConversation([ask, change, updated])
    assert.equal(replies.length, 1)
    assert.equal(replies[0].confirm, true)
    assert.equal(replies[0].text, updated)
    const latest = (await state()).messages.find((m) => m.text === change)
    assert.equal(replies[0].messageId, latest.id)
    assert.equal(latest.status, 'replied')
    await page.getByText('等待客户留言。').waitFor()
    await shot('workbench-confirmed')

    // Resolve the customer's original multi-line revision explicitly, without guessing a quote or price.
    const original = (await state()).quotes.find((q) => q.id === 'QT-1026')
    const revision =
      '纸袋改成3700个吧，盒子先不要了，价格还是按昨天的算吧。另外这周不用催我，下周三我联系你。'
    await say(revision)
    const picker = page.getByLabel('选择本次关联报价')
    await picker.waitFor({ timeout: 12000 })
    assert.equal(await picker.inputValue(), '')
    await picker.selectOption('QT-1026')
    await advice.filter({ hasText: '3700' }).waitFor({ timeout: 12000 })
    const answer = await advice.innerText()
    assert.match(answer, /盒子/)
    assert.match(answer, /核对/)
    assert.match(answer, /下周三等您联系/)
    assert.doesNotMatch(answer, /整行|删除|最近一次|BX-01|7,?400|2\.00/)
    await page
      .locator('.desk-facts')
      .getByText(/查无同日报价/)
      .waitFor()
    assert.equal(replies.length, 1)
    assert.deepEqual(
      (await state()).quotes.find((q) => q.id === 'QT-1026'),
      original
    )
    await checkConversation([ask, change, updated, revision])
    await page.locator('.toast').waitFor({ state: 'hidden' })
    await shot('workbench-history')
    console.log('PASS  Explicit quote selection, missing historical price and customer-controlled follow-up')
  } finally {
    await ctx.close()
  }
  console.log(
    'PASS  Guest request, draft persistence, invalidated review, tier update and one approved web reply'
  )
})
