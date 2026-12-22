import assert from 'node:assert/strict'
import { join } from 'node:path'
import { readFile } from 'node:fs/promises'
import { withWorkspace } from './flow-fixture.mjs'

await withWorkspace(async ({ origin, root, page, open, button, state, dialog, narrow, shot }) => {
  await open('inbox', '消息中心')
  const load = async () => {
    await button('导入邮件').click()
    const file = page.locator('input[aria-label="选择 EML 文件"]')
    const req = page.waitForResponse(origin + '/api/mail/preview')
    await file.setInputFiles(join(root, 'docs', 'sample-inquiry.eml'))
    const res = await req
    assert.equal(res.status(), 200)
    await dialog.getByText('小号白色礼品盒询价', { exact: true }).waitFor()
    return res.headers()['x-trace-id']
  }
  const trace = await load()
  assert(!(await state()).messages?.length)
  await narrow()
  await shot('mail-preview')
  await button('选择客户').click()
  await dialog.getByRole('button', { name: '木禾生活' }).click()
  assert.equal(await dialog.getByLabel('归属客户').inputValue(), 'c01')
  await button('确认录入').click()
  await page.locator('.inbox-body h3').filter({ hasText: '小号白色礼品盒询价' }).waitFor()
  const msg = (await state()).messages[0]
  assert.equal(msg.sender, 'lin@example.com')
  assert.equal(msg.channel, 'email')
  assert.match(msg.externalId, /^eml:[a-f0-9]{64}$/)
  const traceData = await (await page.request.get(origin + '/api/traces/' + msg.traceId)).json()
  assert(JSON.stringify(traceData).includes(trace))
  assert(!JSON.stringify(traceData).includes(msg.sender))
  console.log('PASS  Local EML preview, manual customer match, capture linked to redacted preview trace')
  await page.getByLabel('回复草稿', { exact: true }).fill('您好，100 个小号白色礼品盒合计 520 元。')
  const downloaded = page.waitForEvent('download')
  await button('导出邮件草稿').click()
  const file = await downloaded
  const draft = await readFile(await file.path(), 'utf8')
  assert.match(draft, /X-Unsent: 1\r\nTo: lin@example\.com\r\n/)
  assert.match(Buffer.from(draft.split('\r\n\r\n')[1], 'base64').toString(), /合计 520 元/)
  assert.equal((await state()).messages[0].status, 'open')
  await load()
  await button('选择客户').click()
  await dialog.getByLabel('归属客户').selectOption('c02')
  await button('确认录入').click()
  await button('查看已有消息').click()
  await dialog.waitFor({ state: 'hidden' })
  assert.equal((await state()).messages.length, 1)
  assert.equal((await state()).messages[0].customerId, 'c01')
  console.log('PASS  Unsent EML draft, decoded total, duplicate file cannot attach to another customer')
  await button('导入邮件').click()
  await page
    .locator('input[aria-label="选择 EML 文件"]')
    .setInputFiles({
      name: 'unsupported.eml',
      mimeType: 'message/rfc822',
      buffer: Buffer.from('From: lin@example.com\r\nContent-Type: text/html\r\n\r\n<p>ignored</p>'),
    })
  await dialog.getByRole('alert').filter({ hasText: '纯文本' }).waitFor()
  assert.equal((await state()).messages.length, 1)
  console.log('PASS  HTML-only messages rejected without persisting an inquiry')
})
