import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { withWorkspace } from './flow-fixture.mjs'

// Use an isolated, loopback-only visitor and a real local suggestion and draft.
// Demo accounts have no provider. Overlay the preview and model responses only
// in this browser; no provider credentials or upstream requests are involved.
await withWorkspace(async ({ page, origin, state, open, button, shot }) => {
  const api = origin + '/api/'
  const { user } = await state()
  const room = await page.request.post(api + 'chats', {
    headers: { Origin: origin, 'X-QuoteFlow-User': user.id },
    data: { action: 'chat_new', customerId: 'c01' },
  })
  assert(room.ok(), 'local visitor invitation failed')
  const { token, id } = await room.json()
  const headers = { Origin: origin, 'X-Chat-Invite': token }
  const ask = '我是林晓，要一百个小号礼品盒白色的多少钱'
  const preview = ask.replace('林晓', '【已隐藏】')
  const visitor = await page.request.post(api + 'visitor', {
    headers,
    data: { text: ask, nonce: randomUUID() },
  })
  assert(visitor.ok(), 'local visitor message failed')
  await open('chats/' + id, '会话工作台')
  await button(ask).waitFor()
  await button('接管会话').click()
  const suggestion = page.locator('.desk-suggestion p').filter({ hasText: /520(?:\.00)?\s*元/ })
  await suggestion.waitFor({ timeout: 12000 })
  const original = await suggestion.innerText()
  const review = button('用模型核对')
  const input = page.getByLabel('网页回复', { exact: true })
  const draft = '您好，我再确认一下礼品盒的规格。'
  await input.fill(draft)
  await page.getByText('个人草稿已保存', { exact: true }).waitFor()
  assert.equal(await review.count(), 0)

  const snapshot = await state()
  const board = await (await page.request.get(api + 'workbench')).json()
  const local = board.threads[id]
  const received = snapshot.messages.find((m) => m.text === ask)
  assert.equal(local.latest, received.id)
  assert.equal(local.result.engine, 'local')
  assert.equal(local.draft.text, draft)
  assert(local.check)
  const selection = { provider: 'openai', model: 'gpt-5.4', effort: 'high' }
  const providers = (await (await page.request.get(api + 'deepseek')).json()).providers
  const modelOptions = providers.find((p) => p.id === 'openai')
  const override = { ...selection, model: 'gpt-5.4-mini', effort: 'low' }
  const fallback = '模型未通过校验或暂时不可用，已保留原建议和个人草稿。'
  const checked = '白色小号礼品盒每个 5.20 元，100 个共 520 元。'
  const posted = [],
    unexpected = []
  let probes = 0
  let switched = true
  let thread = { ...local, modelPreview: { text: preview } }
  await page.route(api + '**', async (route) => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    if (request.method() === 'GET') {
      if (path === '/api/state')
        return route.fulfill({ json: { ...snapshot, model: selection.model, selection, modelOptions } })
      if (path === '/api/workbench')
        return route.fulfill({ json: { ...board, threads: { ...board.threads, [id]: thread } } })
      if (path === '/api/deepseek') {
        probes++
        const current = switched ? { ...selection, model: 'gpt-4.1-mini' } : selection
        return route.fulfill({ json: { active: true, checking: false, providers, selection: current } })
      }
      return route.fallback()
    }
    if (path === '/api/workbench' && request.postDataJSON().action === 'seen') return route.fallback()
    if (path !== '/api/workbench/model' || request.method() !== 'POST') {
      unexpected.push(path)
      return route.abort()
    }
    posted.push(request.postDataJSON())
    const traceId = randomUUID().replaceAll('-', '')
    const passed = posted.length === 2
    if (passed) {
      thread = {
        ...local,
        check: 'reviewed',
        result: { ...local.result, engine: 'model', traceId, reply: checked },
      }
    }
    return route.fulfill({
      json: {
        thread,
        traceId,
        outcome: passed ? 'model' : 'fallback',
        message: passed ? '模型已核对询价，本地核价一致。个人草稿已保留，未发送。' : fallback,
      },
    })
  })
  await page.reload()
  await review.waitFor()
  await page.getByLabel('对话模型', { exact: true }).selectOption('id:gpt-5.4-mini')
  await page.getByLabel('对话推理强度', { exact: true }).selectOption('low')
  await shot('picker-desk')
  const sendConsent = page.getByLabel('确认发给当前客户')
  await sendConsent.check()
  assert(await review.isDisabled())
  await sendConsent.uncheck()
  assert.equal(probes, 0)
  async function decide(accept) {
    const before = probes
    const dialog = page.waitForEvent('dialog')
    const click = review.click()
    const prompt = await dialog
    const message = prompt.message()
    if (accept) await prompt.accept()
    else await prompt.dismiss()
    await click
    assert.equal(prompt.type(), 'confirm')
    assert.equal(probes, before + 1)
    assert.match(message, /OpenAI/i)
    assert(message.includes(override.model) && message.includes('低'))
    assert.match(message, /费用|计费|收费/)
    assert(message.includes(preview))
    assert(!message.includes('林晓') && !message.includes(draft))
  }
  async function assertPrivate(count) {
    const payload = { messageId: received.id, check: local.check, confirm: true, selection, override }
    assert.deepEqual(posted, Array(count).fill(payload))
    assert.equal(await input.inputValue(), draft)
    assert(!(await sendConsent.isChecked()))
    assert(await button('发送回复').isDisabled())
    assert.deepEqual(unexpected, [])
    const feed = await (await page.request.get(api + 'visitor?since=-1', { headers })).json()
    assert.deepEqual(
      feed.lines.map((l) => l.text),
      [ask]
    )
    const current = (await state()).messages.find((m) => m.id === received.id)
    assert.equal(current.status, 'open')
    assert(!current.reply)
  }
  // A model switch in another tab invalidates the provider shown by this view.
  await review.click()
  const warning = page.getByRole('alert').filter({ hasText: '模型连接' })
  await warning.waitFor()
  await assertPrivate(0)
  assert.equal(probes, 1)
  switched = false
  await warning.getByRole('button', { name: '刷新' }).click()
  await decide(false)
  await assertPrivate(0)
  assert.equal(await suggestion.innerText(), original)
  await decide(true)
  await page.getByText(fallback, { exact: false }).first().waitFor()
  await assertPrivate(1)
  assert.equal(await suggestion.innerText(), original)
  await shot('desk-model-fallback')
  await decide(true)
  await suggestion.filter({ hasText: checked }).waitFor()
  await page.getByText(/已用模型核对.*仅内部可见/).waitFor()
  await assertPrivate(2)
  assert.equal(await review.count(), 0)
  await shot('desk-model-checked')
})
console.log('PASS · reviewed preview, cancel, fallback and private model suggestion (offline provider)')
