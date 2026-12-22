import assert from 'node:assert/strict'
import { withWorkspace } from './flow-fixture.mjs'

await withWorkspace(async ({ origin, page, open, button, state, shot, narrow }) => {
  const tab = (name) => page.locator('.qfr-filters').getByRole('button', { name: new RegExp('^' + name) })
  const rows = page.locator('.qfr-item')
  const reminderState = async () => {
    const response = await page.request.get(origin + '/api/reminders')
    assert(response.ok())
    return response.json()
  }
  await open('today', '今日待办')
  await page.locator('a[href="#reminders"]').first().click()
  await page.getByRole('heading', { name: '站内提醒' }).waitFor()
  await rows.first().waitFor()
  const initial = await reminderState()
  assert(initial.pulse.checkedAt && !initial.pulse.failed, 'Startup sweep missing')
  const due = (await state()).agenda.filter((r) => r.kind === 'follow')
  assert.equal(initial.unread, due.length)
  assert(initial.unread > 1)
  await narrow()
  await shot('reminders')
  const first = initial.items[0]
  const row = rows.filter({ has: page.locator('a[href="#quote/' + first.key + '"]') })
  await row.getByRole('button', { name: '标为已读' }).click()
  await row.waitFor({ state: 'detached' })
  await page.reload()
  await rows.first().waitFor()
  assert.equal(await rows.count(), initial.unread - 1)
  await tab('已读').click()
  await row.waitFor()
  const trace = await row.locator('.run-link').getAttribute('href')
  assert.equal(trace, '#logs/' + first.traceId)
  const detail = await (await page.request.get(origin + '/api/traces/' + first.traceId)).json()
  assert.equal(detail.operation, 'reminders')
  assert.equal(detail.actorRole, 'system')
  assert.equal(detail.modelCalls, 0)
  await row.getByRole('button', { name: '恢复未读' }).click()
  await row.waitFor({ state: 'detached' })
  await tab('未读').click()
  await row.getByRole('button', { name: '30 分钟后提醒' }).click()
  await row.waitFor({ state: 'detached' })
  await tab('稍后').click()
  await row.getByText(/重新提醒/).waitFor()
  assert.equal((await reminderState()).unread, initial.unread - 1)
  console.log(
    'PASS  Reminder worker startup, navigation, persisted read, snooze, system Trace and narrow layout'
  )
  async function scan() {
    const [res] = await Promise.all([
      page.waitForResponse((r) => r.url().endsWith('/api/reminders') && r.request().method() === 'POST'),
      button('立即检查').click(),
    ])
    assert.equal(res.status(), 200)
    return res.json()
  }
  const revision = (await state()).revision
  assert.equal((await scan()).changed, false)
  assert.equal((await state()).revision, revision)
  await row.locator('a[href="#quote/' + first.key + '"]').click()
  await page.getByRole('heading', { name: '报价详情' }).waitFor()
  await page.locator('.followlink').click()
  await page.getByRole('dialog').getByRole('checkbox').check()
  await button('确认调整跟进').click()
  await page.getByText('等待客户主动联系，仅作内部提醒', { exact: true }).waitFor()
  await open('reminders', '站内提醒')
  await scan()
  await row.getByText('仅内部核对', { exact: true }).waitFor()
  const checked = await reminderState()
  const after = checked.items.filter((item) => item.key === first.key)
  assert.equal(after.length, 1)
  assert(after[0].internal && after[0].id !== first.id)
  assert.equal(checked.pending, 0)
  console.log('PASS  Idle scan does not bump workspace revision, contact hold replaces the previous reminder')

  await open('home', '今天想给谁报价？')
  const headers = { 'X-QuoteFlow-User': (await state()).user.id }
  async function anotherWindow(action, status) {
    const result = await page.request.post(origin + '/api/reminders', {
      headers,
      data: { action, id: after[0].id, status },
    })
    assert.equal(result.status(), 200)
    const [response] = await Promise.all([
      page.waitForResponse((r) => r.url().endsWith('/api/reminders?summary=1')),
      page.evaluate(() => document.dispatchEvent(new Event('visibilitychange'))),
    ])
    assert.equal(response.status(), 200)
    await response.finished()
    await page.evaluate(
      () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve(true))))
    )
  }
  await anotherWindow('read', 'unread')
  await anotherWindow('restore', 'read')
  await page.locator('.toast').filter({ hasText: '新增 1 条站内提醒' }).waitFor()
  console.log('PASS  Server-side unread change triggers a notice when the workspace becomes visible')
})
