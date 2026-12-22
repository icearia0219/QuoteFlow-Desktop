import assert from 'node:assert/strict'
import { withWorkspace } from './flow-fixture.mjs'

// Two local .eml fixtures. No account configuration, model provider or delivery.
await withWorkspace(async ({ origin, page, button, open, dialog, state, narrow, shot }) => {
  const submissions = []
  page.on('request', (req) => {
    if (req.method() === 'POST' && req.url().endsWith('/api/channels'))
      submissions.push(req.postDataJSON().action)
  })
  const actions = async (id, caption) => {
    const response = page.waitForResponse(
      (r) => r.request().method() === 'POST' && r.url() === origin + '/api/' + id
    )
    await button(caption).click()
    const done = await response
    if (!done.ok()) assert.fail(await done.text())
    return done.json()
  }
  await open('inbox/mail', '消息中心')
  await page.getByLabel('只看邮件').waitFor()
  assert(await page.getByLabel('只看邮件').isChecked())
  const load = async (id, text, parent) => {
    await button('导入邮件').click()
    const subject = parent ? 'Re: 白色礼盒询价' : '白色礼盒询价'
    const raw = [
      'From: lin@example.org',
      'Subject: ' + subject,
      'Message-ID: <' + id + '@example.org>',
      ...(parent ? ['In-Reply-To: <' + parent + '@example.org>'] : []),
      'Content-Type: text/plain; charset=UTF-8',
      '',
      text,
    ].join('\r\n')
    await dialog
      .getByLabel('选择 EML 文件')
      .setInputFiles({ name: id + '.eml', mimeType: 'message/rfc822', buffer: Buffer.from(raw) })
    await dialog.getByText(subject, { exact: true }).waitFor()
    await button('选择客户').click()
    await dialog.getByLabel('归属客户').selectOption('c01')
    if (parent) {
      await button('只取本次来信').click()
      assert.equal(await dialog.getByLabel('消息正文').inputValue(), text.split('\n')[0])
      const consent = dialog.getByRole('switch')
      assert(!(await consent.isChecked()))
      await consent.check()
      await shot('mail-thread-excerpt')
    }
    const row = await actions('messages', '确认录入')
    await page.waitForURL(origin + '/#inbox/' + row.id)
    await page.locator('.inbox-body').getByText(subject, { exact: true }).first().waitFor()
    return row
  }
  const first = await load('first', '100 个小号白色礼品盒多少钱？')
  assert.equal(await page.getByLabel('对话模型').inputValue(), 'local')
  const result = await actions('analyze', '解析并核价')
  assert.equal(result.engine, 'local')
  assert.equal(result.draft.total, 52000)
  await actions('messages', '存为回复草稿')
  const draft = await actions('quotes', '保存草稿')
  await page.getByRole('link', { name: '来源消息' }).click()
  await page.waitForURL(origin + '/#inbox/' + first.id)
  await page.getByRole('checkbox', { name: /我已在原渠道/ }).check()
  await actions('messages', '登记已回复')
  await page.getByRole('heading', { name: '已登记回复' }).waitFor()
  const revised = '小号白色礼品盒改成 200 个。'
  const next = await load(
    'second',
    revised + '\n\n-----原始邮件-----\n> 之前的旧报价 9999 个\n> private-reference',
    'first'
  )
  assert.equal(next.text, revised)
  const transcript = page.getByRole('region', { name: '往来邮件' })
  await transcript.getByText('往来邮件 · 2 封').waitFor()
  assert.match(await transcript.innerText(), /我方回复 · 已登记/)
  assert.equal(
    await transcript.getByRole('link', { name: new RegExp(draft.id) }).getAttribute('href'),
    '#quote/' + draft.id
  )
  assert(!JSON.stringify(await state()).includes('private-reference'))
  await transcript.getByText('查看核对前的纯文本原文').click()
  await transcript.getByText(/private-reference/).waitFor()
  await transcript.getByText('查看核对前的纯文本原文').click()
  await narrow()
  await page.reload()
  await transcript.getByText('往来邮件 · 2 封').waitFor()
  await shot('mail-thread')
  const compose = page.getByLabel('回复草稿', { exact: true })
  await compose.fill('仅个人草稿')
  assert(await button('定位来信').isDisabled())
  await compose.fill('')
  await button('定位来信').click()
  await page.waitForURL(origin + '/#inbox/' + first.id)
  await transcript.locator('[aria-current="step"]').getByText(first.text).waitFor()
  await button('定位来信').click()
  await page.waitForURL(origin + '/#inbox/' + next.id)
  await button('选作原报价').click()
  assert.equal(await page.getByLabel('询价关联报价').inputValue(), draft.id)
  const sent = page.waitForRequest((r) => r.url() === origin + '/api/analyze')
  const current = await actions('analyze', '解析并核价')
  const req = (await sent).postDataJSON()
  assert.equal(req.message, revised)
  assert.equal(req.route.mode, 'local')
  assert(!JSON.stringify(req).includes('private-reference'))
  assert.equal(current.engine, 'local')
  assert.equal(current.draft.items[0].qty, 200)
  assert.equal(current.draft.total, 90000)
  assert.deepEqual(submissions, [])
  assert.equal((await state()).messages[0].status, 'open')
})
console.log(
  'PASS · EML reply headers, optional original retention, source navigation, local Agent repricing and no delivery'
)
