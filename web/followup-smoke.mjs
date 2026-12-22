import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { withWorkspace } from './flow-fixture.mjs'

// Set dates in a stopped, disposable test workspace. The actual scheduler,
// source lookup, permissions, read/snooze/finish and trace paths run normally.
await withWorkspace(
  async ({ origin, page, open, button, state, narrow, dialog, shot, seedTeam, restartServer }) => {
    const sample = (await state()).products.find((p) => p.sku === 'BG-01')
    await page.goto('about:blank')
    await page.context().clearCookies()
    const account = { username: 'personal.followup', password: randomUUID(), name: '叶晴', personal: true }
    const response = await page.request.post(origin + '/api/auth/register', {
      headers: { Origin: origin },
      data: account,
    })
    assert.equal(response.status(), 200)
    const initial = await state()
    const { user, today } = initial
    const date = (days) =>
      new Date(Date.parse(today + 'T00:00:00Z') - days * 86400000).toISOString().slice(0, 10)
    const stamp = (days) => date(days) + 'T10:00:00+08:00'
    const raw = '想订500个牛皮纸袋，请报个价。'
    await seedTeam(user.teamId, (w) => {
      w.customers = ['桔梗花店', '织野文化', '南街书屋'].map((name, n) => ({
        id: 'C' + n,
        name,
        contact: '周先生',
      }))
      w.products = [sample]
      w.quotes = w.customers.map(({ id, name, contact }, n) => ({
        id: 'QT-100' + n,
        customerId: id,
        clientName: name,
        clientContact: contact,
        title: '牛皮纸袋报价',
        version: 1,
        revision: 4,
        status: 'sent',
        authorId: user.id,
        authorName: user.name,
        sentAt: stamp(n === 2 ? 1 : 4),
        date: date(n === 2 ? 1 : 4),
        followUp: today,
        awaitCustomer: n === 1,
        total: 100000,
        questions: [],
        warnings: [],
        items: [
          {
            productId: sample.id,
            sku: sample.sku,
            name: sample.name,
            qty: 500,
            unit: sample.unit,
            price: 200,
            standard: 200,
            evidence: '500个牛皮纸袋',
          },
        ],
      }))
      w.messages = [
        {
          id: 'MSG-100',
          customerId: 'C0',
          quoteId: 'QT-1000',
          version: 1,
          channel: 'email',
          sender: 'client@example.com',
          text: raw,
          createdAt: stamp(5),
          status: 'replied',
          repliedAt: stamp(5),
          repliedBy: user.name,
          reply: '收到，稍后为您报价。',
          revision: 1,
          createdBy: user.name,
        },
      ]
    })
    const login = async () => {
      await page.goto(origin)
      await page.getByLabel('用户名', { exact: true }).fill(account.username)
      await page.getByLabel('密码', { exact: true }).fill(account.password)
      await button('登录').click()
      await page.locator('.entrypoint').waitFor()
    }
    await login()
    const actions = []
    page.on('request', (r) => {
      if (r.method() !== 'POST') return
      actions.push([new URL(r.url()).pathname, r.postDataJSON().action])
    })
    const pre = await state()
    const quiet = pre.agenda.filter((r) => r.kind === 'quiet')
    assert.equal(quiet.length, 1)
    assert.equal(quiet[0].key, 'QT-1000')
    assert.equal(quiet[0].messageId, 'MSG-100')
    assert.equal(pre.agenda.filter((r) => r.key === quiet[0].key).length, 1)
    const quick = page.locator('.qf-today-strip a[href="#today/quiet"]')
    await quick.click()
    const task = page.locator('.qf-quiet-row')
    await task.getByText(/报价发出 4 天/).waitFor()
    assert.equal(await page.locator('.qf-agenda-row').count(), 1)
    await narrow()
    await shot('quiet-agenda')
    await task.getByRole('link', { name: '查看原话' }).click()
    await page.waitForURL(/#inbox\/MSG-100$/)
    await page.locator('.inbox-text').filter({ hasText: raw }).waitFor()
    await open('board', '商机看板')
    await button('报价回看').click()
    const card = page.locator('.qfb-card')
    await card.getByText('桔梗花店').waitFor()
    assert.equal(await page.locator('.qfb-lane[data-stage="pending"]').count(), 0)
    assert.equal(await page.locator('.qfb-lane').count(), 3)
    assert.equal(await card.count(), 1)
    assert.match(await card.innerText(), /待回看 · \d{2}\/\d{2} 发出/)
    await narrow()
    await shot('quiet-board')
    await page.getByRole('link', { name: '打开今日待办' }).click()
    await task.getByRole('link', { name: '管理提醒' }).click()
    await page.waitForURL(/#reminders\/quiet$/)
    const scan = async () => {
      const response = page.waitForResponse(
        (r) => r.request().method() === 'POST' && r.url().endsWith('/api/reminders')
      )
      await button('立即检查').click()
      assert((await response).ok())
      await button('立即检查').waitFor()
    }
    await scan()
    const row = page.locator('.qfr-item').filter({ hasText: '桔梗花店' })
    await row.waitFor()
    assert.equal(await page.locator('.qfr-item').count(), 1)
    await page.getByRole('link', { name: '查看全部提醒' }).waitFor()
    await narrow()
    await shot('quiet-reminders')
    const target = row.getByRole('link', { name: '查看原话' })
    assert.equal(await target.getAttribute('href'), '#inbox/MSG-100')
    const tab = (name) => page.locator('.qfr-filters').getByRole('button', { name: new RegExp('^' + name) })
    await row.getByRole('button', { name: '30 分钟后提醒' }).click()
    await row.waitFor({ state: 'detached' })
    await tab('稍后').click()
    await row.getByText(/重新提醒/).waitFor()
    await row.getByRole('button', { name: '标为已读' }).click()
    await row.waitFor({ state: 'detached' })
    await tab('已读').click()
    await row.getByRole('button', { name: '结束本轮' }).click()
    await dialog.getByText(/清空这份报价的跟进日期/).waitFor()
    await narrow()
    await button('取消').click()
    assert.equal((await state()).quotes[0].followUp, today)
    assert(!actions.some(([, action]) => action === 'done'))
    await row.getByRole('button', { name: '结束本轮' }).click()
    await button('确认结束').click()
    await dialog.waitFor({ state: 'detached' })
    await row.waitFor({ state: 'detached' })
    assert.equal(actions.filter(([, action]) => action === 'done').length, 1)
    assert(actions.every(([path]) => path === '/api/reminders'))
    const after = await state()
    assert(!after.agenda.some((r) => r.key === 'QT-1000'))
    assert.equal(after.quotes[0].followUp, '')
    assert.equal(after.quotes[0].total, 100000)
    assert.equal(after.quotes[0].status, 'sent')
    assert.deepEqual(after.messages, pre.messages)
    assert.deepEqual(after.quotes.slice(1), pre.quotes.slice(1))
    console.log(
      'PASS  Quote review, source link, board filter, snooze, read, cancel and finish with no outbound action'
    )
    await page.goto('about:blank')
    await restartServer()
    await login()
    await open('reminders', '站内提醒')
    await scan()
    await page.locator('.qfr-item').first().waitFor()
    assert.equal(await row.count(), 0)
    assert.equal(await button('结束本轮').count(), 0)
    assert.equal((await state()).quotes[0].followUp, '')
    console.log(
      'PASS  Restart does not recreate a completed quote reminder or offer actions on held and recent quotes'
    )
  }
)
