import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { readFile } from 'node:fs/promises'
import { withWorkspace } from './flow-fixture.mjs'

// Exercise the actual download, upload and key binding in an isolated local store.
await withWorkspace(async ({ origin, page, open, button, state, narrow, shot, restartServer }) => {
  const product = { ...(await state()).products.find((item) => item.sku === 'BG-01'), id: '' }
  await page.context().clearCookies()
  const original = { username: 'backup.owner', name: '何笙', password: randomUUID(), personal: true }
  const copy = { username: 'backup.copy'.padEnd(20, 'x'), password: randomUUID() + '📦'.repeat(28) }
  const post = async (path, data, owner = '') => {
    const r = await page.request.post(origin + '/api/' + path, {
      headers: { Origin: origin, 'X-QuoteFlow-User': owner },
      data,
    })
    if (!r.ok()) assert.fail(await r.text())
    return r.json()
  }
  const { user } = await post('auth/register', original)
  assert(user.personal)
  await post('customers', { name: '备份客户青杉' }, user.id)
  await post('products', product, user.id)
  await page.goto(origin)
  const field = (name) => page.getByLabel(name, { exact: true })
  await field('客户询价').fill('牛皮纸袋500个')
  await button('解析询价').click()
  await page.locator('p.reply').waitFor()
  await button('保存草稿').click()
  await button('确认报价').waitFor()
  const originalData = await state()
  const q = originalData.quotes[0]
  assert.equal(q.status, 'draft')
  assert(!q.warnings?.length)
  await open('settings', '工作区设置')
  const region = page.getByRole('region', { name: '个人备份' })
  const download = page.waitForEvent('download')
  await button('下载加密备份').click()
  const saved = await download
  assert.match(saved.suggestedFilename(), /\.qfb$/)
  const raw = await readFile(await saved.path(), 'utf8')
  assert(raw.startsWith('QF1.'))
  for (const value of [original.username, original.password, originalData.customers[0].name])
    assert(!raw.includes(value))
  const preview = async (data) => {
    const chooser = page.waitForEvent('filechooser')
    await button('从备份恢复').click()
    await (
      await chooser
    ).setFiles({ name: 'qa.qfb', mimeType: 'application/octet-stream', buffer: Buffer.from(data) })
  }
  await preview(raw.slice(0, -12))
  await region.getByText(/无法验证备份/).waitFor()
  const restore = button('确认恢复为新账号')
  assert.equal(await restore.count(), 0)
  await preview(raw)
  await restore.waitFor()
  await region.getByText(/1 位客户.*1 种商品.*1 份报价/).waitFor()
  await narrow()
  await region.scrollIntoViewIfNeeded()
  await shot('personal-backup')
  await field('副本账号').fill(copy.username + 'x')
  await field('副本密码').fill(copy.password)
  await field('再次输入密码').fill(copy.password)
  await restore.click()
  await region.getByText(/用户名需为 3–20 位/).waitFor()
  await field('副本账号').fill(copy.username)
  await field('副本密码').fill(copy.password + 'x')
  await restore.click()
  await region.getByText(/密码需为 8–64 个字符/).waitFor()
  await field('副本密码').fill(copy.password)
  await field('再次输入密码').fill(randomUUID())
  await restore.click()
  await region.getByText('两次密码输入不一致。').waitFor()
  await field('再次输入密码').fill(copy.password)
  await restore.click()
  await region.getByText(/已创建副本/).waitFor()
  const preserved = await state()
  assert.equal(preserved.user.id, user.id)
  assert.deepEqual(preserved.quotes, originalData.quotes)
  console.log(
    'PASS  Encrypted backup download, integrity check, preview, mismatched password and copy creation'
  )
  await page.goto('about:blank')
  await restartServer()
  await page.goto(origin)
  const login = async (u) => {
    await field('用户名').fill(u.username)
    await field('密码').fill(u.password)
    await button('登录').click()
    await page.locator('.entrypoint').waitFor()
    return state()
  }
  const cloned = await login(copy)
  assert(cloned.user.personal && cloned.user.id !== user.id && cloned.user.teamId !== user.teamId)
  assert.deepEqual(cloned.customers, originalData.customers)
  assert(!cloned.quotes[0].submittedBy)
  assert.equal(cloned.quotes[0].authorId, cloned.user.id)
  assert.equal(cloned.quotes[0].total, q.total)
  assert.equal(cloned.model, '')
  assert(cloned.logs.every((r) => !r.traceId))
  await open('quote/' + q.id, '报价详情')
  await button('确认报价').click()
  await page.locator('.titleline').getByText('已确认').waitFor()
  assert.equal(await page.getByRole('dialog').count(), 0)
  const exported = page.waitForEvent('download')
  await page.getByRole('link', { name: '导出 Excel' }).click()
  const spreadsheet = await exported
  assert.match(spreadsheet.suggestedFilename(), /\.xlsx$/)
  assert.equal(await spreadsheet.failure(), null)
  const confirmed = await state()
  assert.equal(confirmed.quotes[0].status, 'approved')
  assert.equal(confirmed.logs[0].action, '本人确认报价')
  assert(!confirmed.quotes[0].submittedBy && !confirmed.quotes[0].reviewedBy)
  await open('settings', '工作区设置')
  await preview(raw)
  await region.getByText(/无法验证备份/).waitFor()
  assert.equal(await restore.count(), 0)
  await button('退出登录').click()
  const current = await login(original)
  assert.deepEqual(current.quotes, originalData.quotes)
  console.log(
    'PASS  Cold restart, isolated copy, one-click confirmation on restored draft, block cross-account file, preserve original'
  )
})
