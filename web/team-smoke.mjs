import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { join } from 'node:path'

// All identities and sales records live only in smoke.mjs's temporary server.
export async function verifyAccounts(browser, origin) {
  const issues = []
  const tab = async () => {
    const p = await browser.newPage({ viewport: { width: 1420, height: 970 } })
    p.setDefaultTimeout(5000)
    p.on('pageerror', (e) => issues.push(e.message))
    await p.goto(origin)
    return p
  }
  const btn = (p, name) => p.getByRole('button', { name, exact: true })
  const field = (p, name) => p.getByLabel(name, { exact: true })
  const shot = async (p, name) => {
    if (!process.env.QF_SHOTS) return
    await p.locator('.toast').waitFor({ state: 'hidden', timeout: 6000 })
    if (name === 'approved')
      await p
        .locator('.qf-approval')
        .screenshot({ path: join(process.env.QF_SHOTS, 'review-panel.png'), animations: 'disabled' })
    await p.screenshot({
      path: join(process.env.QF_SHOTS, name + '.png'),
      fullPage: true,
      animations: 'disabled',
    })
  }
  const password = randomUUID()
  const signUp = async (p, name, username, code) => {
    await btn(p, '注册账号').click()
    await btn(p, '团队注册').click()
    await btn(p, code ? '使用邀请码' : '创建团队').click()
    await field(p, '姓名').fill(name)
    await field(p, '用户名').fill(username)
    await field(p, '密码').fill(password)
    await field(p, code ? '邀请码' : '工作区名称').fill(code || name + '的团队')
    await btn(p, '创建账号').click()
    await p.locator('.entrypoint').waitFor()
  }
  const state = async (p) => (await p.request.get(origin + '/api/state')).json()
  const owner = await tab()
  await btn(owner, '进入演示工作区').waitFor()
  await shot(owner, 'login')
  await owner.setViewportSize({ width: 390, height: 844 })
  assert(await owner.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
  await owner.setViewportSize({ width: 1420, height: 970 })
  await signUp(owner, '陈禾', 'demo.owner')
  assert.equal((await state(owner)).quotes.length, 0)
  await owner.goto(origin + '/#settings')
  await btn(owner, '邀请成员').click()
  await owner.getByRole('dialog').locator('select').selectOption('reviewer')
  await btn(owner, '生成邀请码').click()
  const code = await field(owner, '邀请码').inputValue()
  assert(code.length >= 16)
  await btn(owner, '完成').click()
  const reviewer = await tab()
  await signUp(reviewer, '李清', 'demo.reviewer', code)
  assert.equal((await state(reviewer)).user.role, 'reviewer')
  await btn(owner, '刷新成员列表').click()
  await owner.getByText('@demo.reviewer', { exact: true }).waitFor()
  await shot(owner, 'team')
  console.log('PASS  Register, invite, join in a second browser, verify roster')
  await owner.goto(origin + '/#customers')
  await btn(owner, '新增客户').click()
  await field(owner, '客户名称').fill('山川文化')
  await btn(owner, '保存').click()
  await owner.locator('dialog').waitFor({ state: 'detached' })
  await owner.goto(origin + '/#products')
  await btn(owner, '新增商品').click()
  await field(owner, '商品名称').fill('白色礼品盒（小号）')
  await field(owner, '商品编码 SKU').fill('BX-02')
  await field(owner, '库存数量').fill('2000')
  await field(owner, '第1档单价').fill('5.20')
  await btn(owner, '保存').click()
  await owner.locator('dialog').waitFor({ state: 'detached' })
  await owner.goto(origin + '/#home')
  await field(owner, '客户询价').fill('要一百个小号礼品盒白色的多少钱')
  await btn(owner, '解析询价').click()
  const reply = await owner.locator('p.reply').innerText()
  assert(
    reply.includes('100 个小号白色礼品盒') && reply.includes('单价 5.20 元') && reply.includes('合计 520 元'),
    reply
  )
  await shot(owner, 'reply')
  await field(owner, '白色礼品盒（小号）数量').fill('101')
  await owner.getByText('报价已调整，请重新解析询价以更新回复建议。').waitFor()
  assert.equal(await btn(owner, '复制').count(), 0)
  await field(owner, '白色礼品盒（小号）数量').fill('100')
  await btn(owner, '复制').waitFor()
  console.log('PASS  Hide stale customer reply after manual edits')
  await btn(owner, '保存草稿').click()
  await owner.waitForURL(/#quote\/QT-\d+$/)
  await btn(owner, '提交审核').click()
  await btn(owner, '确认提交审核').click()
  await owner.getByText(/不能自行审核/).waitFor()
  assert.equal(await btn(owner, '审核通过').count(), 0)
  await reviewer.goto(origin + '/#quotes')
  await reviewer.reload()
  await reviewer.getByText('待我审核', { exact: false }).first().waitFor({ state: 'attached' })
  const pending = (await state(reviewer)).quotes[0]
  assert.equal(pending.status, 'pending')
  await reviewer.goto(origin + '/#quote/' + pending.id)
  await btn(reviewer, '审核通过').click()
  await btn(reviewer, '确认审核通过').click()
  await reviewer.locator('.titleline').getByText('已审核').waitFor()
  const approved = (await state(owner)).quotes[0]
  assert.equal(approved.total, 52000)
  assert.equal(approved.reviewerName, '李清')
  assert.equal(approved.submitterName, '陈禾')
  assert.notEqual(approved.reviewedBy, approved.authorId)
  await shot(reviewer, 'approved')
  console.log(
    'PASS  Create customer + SKU, reproduce user inquiry, block self-approval, second user approves'
  )
  const other = await tab()
  await signUp(other, '梁雨', 'demo.other')
  const empty = await state(other)
  assert.equal(empty.quotes.length + empty.customers.length + empty.products.length + empty.logs.length, 0)
  const traceIds = (await state(owner)).logs.slice(0, 4).map((l) => l.traceId)
  assert.equal(new Set(traceIds).size, 4)
  for (const [i, id] of traceIds.entries()) {
    const trace = await (await reviewer.request.get(origin + '/api/traces/' + id)).json()
    if (i < 3) assert.equal(trace.parentTraceId, traceIds[i + 1])
    assert.equal((await other.request.get(origin + '/api/traces/' + id)).status(), 404)
  }
  console.log('PASS  Follow request lineage from reviewer to analysis, block cross-team reads')
  await owner.goto(origin + '/#settings')
  await btn(owner, '退出登录').click()
  await btn(owner, '注册账号').waitFor()
  assert.equal((await owner.request.get(origin + '/api/state')).status(), 401)
  await field(owner, '用户名').fill('demo.owner')
  await field(owner, '密码').fill(password)
  await btn(owner, '登录').click()
  await owner.locator('.entrypoint').waitFor()
  assert.equal((await state(owner)).quotes[0].status, 'approved')
  assert.deepEqual(issues, [])
  console.log('PASS  Independent account separation, logout, login and saved approval')
}
