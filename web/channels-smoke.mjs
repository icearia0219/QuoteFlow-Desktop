import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { withWorkspace } from './flow-fixture.mjs'

await withWorkspace(async ({ origin, page, open, button, state, narrow, dialog, shot }) => {
  const status = page.getByRole('region', { name: '渠道状态' })
  const queue = page.getByRole('region', { name: '待认领' })
  const sync = status.getByRole('button', { name: /^同步/ })
  await open('channels', '渠道接入')
  await status.getByText(/演示工作区不连接真实渠道/).waitFor()
  await sync.first().waitFor()
  assert.equal(await queue.count(), 0)
  for (const b of await sync.all()) assert(await b.isDisabled())
  await status.locator('summary').first().click()
  await status.getByText('QUOTEFLOW_MAIL_PASSWORD', { exact: true }).waitFor()
  assert.equal(await status.locator('input').count(), 0)
  await narrow()
  await shot('channels-demo')
  await page.getByRole('link', { name: '返回消息中心' }).click()
  await page.waitForURL(/#inbox$/)

  // Register an administrator in the isolated server. The fixture strips all channel credentials.
  await page.context().clearCookies()
  await page.goto(origin)
  await button('注册账号').click()
  await button('团队注册').click()
  await button('创建团队').click()
  const field = (name) => page.getByLabel(name, { exact: true })
  await field('姓名').fill('许淼')
  await field('用户名').fill('channels.owner')
  await field('密码').fill(randomUUID())
  await field('工作区名称').fill('云溪包装')
  await button('创建账号').click()
  await page.locator('.entrypoint').waitFor()
  await open('channels', '渠道接入')
  await queue.getByText('暂无待认领消息').waitFor()
  const team = (await state()).user.teamId
  await status.getByText(team, { exact: true }).waitFor()
  for (const b of await sync.all()) assert(await b.isDisabled())
  await narrow()
  await shot('channels-unconfigured')
  await page.evaluate(() => {
    Object.defineProperty(navigator, 'clipboard', {
      value: {
        writeText: async (value) => {
          window.copiedTeam = value
        },
      },
      configurable: true,
    })
  })
  await button('复制团队 ID').click()
  assert.equal(await page.evaluate(() => window.copiedTeam), team)
  await page.evaluate(() => delete navigator.clipboard)
  console.log('PASS  Isolated demo and unconfigured administrator, disabled sync, team ID and mobile layout')

  // Simulated provider results, assignment and inbox read-back. No provider requests or outbound messages.
  await open('customers', '客户管理')
  await button('新增客户').click()
  await field('客户名称').fill('山川文化')
  await button('保存').click()
  await dialog.waitFor({ state: 'detached' })
  const customerId = (await state()).customers[0].id
  const at = '2026-12-14T10:15:00+08:00'
  const mail = {
    id: 'mail-1',
    kind: 'email',
    sender: 'buyer@example.org',
    subject: '纸袋数量和单价',
    sentAt: at,
    text: '纸袋改为 3700 个，按昨天的价格算吧。\n\n> 历史报价',
  }
  const other = { id: 'chat-2', kind: 'wecom', sender: '访客 A', text: '稍后再联系。', sentAt: at }
  const channels = [
    { kind: 'email', name: '邮箱', account: 'sales@example.org' },
    { kind: 'wecom', name: '微信客服', account: '线上客服' },
  ]
  const pending = [],
    calls = [],
    messages = []
  let forbidden = true,
    failed = false
  await page.route(origin + '/api/channels', async (route) => {
    const req = route.request()
    if (req.method() === 'GET') {
      if (failed) return route.fulfill({ status: 503, json: { error: '模拟服务暂时不可用' } })
      return route.fulfill({
        json: {
          teamId: team,
          admin: !forbidden,
          demo: false,
          pending,
          channels: channels.map((c) => ({
            ...c,
            reason: '',
            configured: true,
            skipped: 0,
            waiting: pending.filter((m) => m.kind === c.kind).length,
            lastSync: calls.some((r) => r.kind === c.kind) ? at : '',
          })),
        },
      })
    }
    const body = req.postDataJSON()
    calls.push(body)
    if (body.action === 'sync') {
      pending.push(body.kind === 'email' ? mail : other)
      return route.fulfill({ json: { added: 1, skipped: 0 } })
    }
    if (body.action === 'ignore') {
      pending.splice(
        pending.findIndex((m) => m.id === body.id),
        1
      )
      return route.fulfill({ json: { ok: true } })
    }
    if (body.action === 'assign') {
      messages.push({
        ...mail,
        id: 'MSG-simulated',
        text: body.text,
        customerId: body.customerId,
        channel: mail.kind,
        status: 'open',
        revision: 1,
        createdAt: at,
        createdBy: '许淼',
        updatedAt: at,
        updatedBy: '许淼',
        traceId: '',
      })
      return route.fulfill({ json: { messageId: messages[0].id } })
    }
    return route.fulfill({ status: 400, json: { error: '模拟接口不支持此操作' } })
  })
  await open('channels', '渠道接入')
  await status.getByText(/仅正式团队管理员/).waitFor()
  assert.equal(await queue.count(), 0)
  for (const b of await sync.all()) assert(await b.isDisabled())
  forbidden = false
  await button('刷新状态').click()
  await queue.getByText('暂无待认领消息').waitFor()
  await button('同步邮箱').click()
  await queue.getByText(mail.subject).waitFor()
  await button('同步微信客服').click()
  await queue.getByText(other.text).waitFor()
  await narrow()
  if (process.env.QF_TEST_SHOTS) {
    await page.locator('.toast').waitFor({ state: 'hidden' })
    await shot('channels-simulated')
    await page.setViewportSize({ width: 360, height: 800 })
    await shot('channels-simulated-mobile')
    await page.setViewportSize({ width: 1360, height: 900 })
  }
  failed = true
  await button('刷新状态').click()
  await page.getByRole('alert').filter({ hasText: '模拟服务暂时不可用' }).waitFor()
  assert(await button('同步邮箱').isDisabled())
  assert(await queue.getByRole('button').first().isDisabled())
  failed = false
  await button('重试').click()
  await queue.getByText(other.text).click()
  await button('忽略消息').click()
  await button('返回核对').click()
  assert.equal(calls.length, 2)
  await button('忽略消息').click()
  await button('确认忽略').click()
  await queue.getByText(other.text).waitFor({ state: 'detached' })

  await queue.getByText(mail.subject).click()
  const customer = dialog.getByLabel('归属客户', { exact: true })
  const body = dialog.getByLabel('消息正文', { exact: true })
  const check = dialog.getByRole('checkbox')
  const assign = button('确认入库')
  assert.equal(await customer.inputValue(), '')
  assert.equal(await body.inputValue(), mail.text)
  assert(await assign.isDisabled())
  await customer.selectOption(customerId)
  assert(await assign.isDisabled())
  await check.check()
  const edited = '纸袋改为 3700 个，按 2026 年 12 月 13 日的价格算吧。'
  await body.fill(edited)
  assert(!(await check.isChecked()))
  assert(await assign.isDisabled())
  await check.check()
  await narrow()
  await shot('channels-simulated-review')
  await page.route(origin + '/api/state', async (route) => {
    const original = await route.fetch()
    await route.fulfill({ json: { ...(await original.json()), messages } })
  })
  await assign.click()
  await page.waitForURL(/#inbox\/MSG-simulated$/)
  await page.locator('.inbox-body').getByText(edited, { exact: true }).waitFor()
  assert.deepEqual(calls, [
    { action: 'sync', kind: 'email' },
    { action: 'sync', kind: 'wecom' },
    { action: 'ignore', id: other.id, confirmed: true },
    { action: 'assign', id: mail.id, customerId, text: edited, confirmed: true },
  ])
  console.log(
    'PASS  Simulated channel API only, role gating, sync, retry, ignore, edited assignment and inbox navigation'
  )
})
