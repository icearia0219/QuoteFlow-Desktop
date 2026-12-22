import assert from 'node:assert/strict'
import { withWorkspace } from './flow-fixture.mjs'

// Separate customer and sales browser contexts, both restricted to the ephemeral
// loopback server. Observe only real HTTP responses and the actual visitor feed.
await withWorkspace(async ({ page, origin, button, open, state, shot }) => {
  const replies = []
  page.on('request', (req) => {
    if (req.method() === 'POST' && req.url() === origin + '/api/chats') {
      const command = req.postDataJSON()
      if (command.action === 'chat_reply') replies.push(command)
    }
  })
  const draftSaved = (text) =>
    page.waitForResponse((response) => {
      const req = response.request()
      if (req.method() !== 'POST' || req.url() !== origin + '/api/workbench') return false
      const command = req.postDataJSON()
      return command.action === 'draft' && command.text === text
    })
  await open('chats', '会话工作台')
  await button('邀请客户').click()
  await page.getByLabel('会话客户').selectOption('c01')
  await button('创建会话').click()
  const invite = await page.getByRole('link', { name: '打开客户页' }).getAttribute('href')
  await page.waitForURL(/#chats\/chat[a-f0-9]+$/)
  const room = new URL(page.url()).hash
  const guestContext = await page
    .context()
    .browser()
    .newContext({ viewport: { width: 390, height: 780 } })
  try {
    await guestContext.route('**/*', (route) =>
      new URL(route.request().url()).origin === origin ? route.continue() : route.abort()
    )
    const guest = await guestContext.newPage()
    guest.setDefaultTimeout(10000)
    await guest.goto(origin + invite)
    assert.equal((await guestContext.request.get(origin + '/api/workbench')).status(), 401)
    const ask = '要一百个小号礼品盒白色的多少钱'
    await guest.getByLabel('咨询内容').fill(ask)
    await guest.getByRole('button', { name: '发送消息' }).click()
    const guestLines = guest.locator('.chat-bubble')
    await guestLines.filter({ hasText: ask }).waitFor()
    await button(ask).waitFor()
    await button('接管会话').click()
    const suggestion = page.locator('.desk-suggestion p').filter({ hasText: /520(?:\.00)?\s*元/ })
    await suggestion.waitFor({ timeout: 12000 })
    const recommended = await suggestion.innerText()
    assert.match(recommended, /5\.20/)
    const input = page.getByLabel('网页回复', { exact: true })
    const confirm = page.getByLabel('确认发给当前客户')
    const send = button('发送回复')
    const saved = page.getByText('个人草稿已保存', { exact: true })
    const alert = page.locator('.desk-guard[role="alert"]')
    const message = async () => (await state()).messages.find((m) => m.text === ask)
    const received = await message()
    async function assertPrivate() {
      const m = await message()
      assert.equal(m.status, 'open')
      assert(!m.reply)
      assert.equal(replies.length, 0)
      assert.deepEqual(await guestLines.allTextContents(), [ask])
      assert.equal(await page.locator('.desk-dialog .outgoing').count(), 0)
    }

    await button('采纳到草稿').click()
    assert.equal(await input.inputValue(), recommended)
    const wrong = recommended.replace(/520(?=(?:\.00)?\s*元)/, '5200')
    assert.notEqual(wrong, recommended)
    const badResponse = draftSaved(wrong)
    await input.fill(wrong)
    const bad = await (await badResponse).json()
    assert.equal(bad.draft.text, wrong)
    assert.match(bad.draftIssue, /单价或合计|金额/)
    await saved.waitFor()
    await alert.waitFor()
    assert.equal(await alert.innerText(), bad.draftIssue)
    assert(await confirm.isDisabled())
    assert(await send.isDisabled())
    await guest.reload()
    await guestLines.filter({ hasText: ask }).waitFor()
    await assertPrivate()
    await shot('desk-reply-guard')

    // Leave in the unsaved state, before the normal debounce can persist it.
    // Remount the room, then reload to drop any in-memory draft buffer.
    const corrected = '林女士，' + recommended
    const nextDraft = draftSaved(corrected)
    await input.fill(corrected)
    const unsaved = await page.evaluate(() => {
      const editing = Array.from(document.querySelectorAll('.desk-stack footer small')).some(
        (node) => node.textContent.trim() === '未保存'
      )
      location.hash = '#customers'
      return editing
    })
    assert(unsaved, 'route change must precede the debounced save')
    await page.getByRole('heading', { name: '客户管理', exact: true }).waitFor()
    // Verify the previous view flushed the edit. Returning first would let
    // a second timer in the remounted editor hide a missing save on exit.
    const clean = await (await nextDraft).json()
    await page.evaluate((hash) => {
      location.hash = hash
    }, room)
    assert.equal(clean.draft.text, corrected)
    assert.equal(clean.draft.for, received.id)
    assert(clean.draft.revision > bad.draft.revision)
    assert(!clean.draftIssue)
    await input.waitFor()
    await page.reload()
    await saved.waitFor()
    assert.equal(await input.inputValue(), corrected)
    assert.equal(await alert.count(), 0)
    assert(await confirm.isEnabled())
    assert(!(await confirm.isChecked()))
    assert(await send.isDisabled())
    await assertPrivate()
    await shot('desk-reply-restored')

    await confirm.check()
    assert.equal(await page.locator('.desk-preview p').innerText(), corrected)
    assert(await send.isEnabled())
    await assertPrivate()
    await send.click()
    await guest.getByText(corrected, { exact: true }).waitFor()
    await guest.reload()
    await guest.getByText(corrected, { exact: true }).waitFor()
    assert.deepEqual(await guestLines.allTextContents(), [ask, corrected])
    assert.equal(replies.length, 1)
    assert.equal(replies[0].messageId, received.id)
    assert.equal(replies[0].text, corrected)
    assert.equal(replies[0].confirm, true)
    const m = await message()
    assert.equal(m.status, 'replied')
    assert.equal(m.reply, corrected)
  } finally {
    await guestContext.close()
  }
})
console.log(
  'PASS · wrong total blocked, private draft survives immediate navigation, one confirmed web reply'
)
