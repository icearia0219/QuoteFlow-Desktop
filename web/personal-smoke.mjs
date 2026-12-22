import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { withWorkspace } from './flow-fixture.mjs'

// Create a real account, quote and export before simulating old pending records.
await withWorkspace(
  async ({ origin, page, open, button, state, narrow, dialog, shot, restartServer, seedTeam }) => {
    const field = (name) => page.getByLabel(name, { exact: true })
    const username = 'lin'
    const password = randomUUID().slice(0, 7) + '📦'
    await page.context().clearCookies()
    await page.goto(origin)
    await button('注册账号').click()
    await page.getByRole('heading', { name: '注册个人账号' }).waitFor()
    assert.equal(await page.locator('form input').count(), 3)
    assert.equal(await field('工作区名称').count(), 0)
    assert.equal(await button('使用邀请码').count(), 0)
    await button('团队注册').click()
    await button('使用邀请码').click()
    await field('邀请码').fill('do-not-send')
    await button('返回个人注册').click()
    assert.equal(await field('邀请码').count(), 0)
    await narrow()
    await shot('personal-register')
    await field('姓名').fill('高悦')
    const signups = []
    page.on('request', (r) => {
      if (r.url() === origin + '/api/auth/register') signups.push(r.method())
    })
    const warning = page.getByRole('alert')
    for (const [name, secret, error] of [
      ['li', password, '用户名需为 3–20 位'],
      ['a'.repeat(21), password, '用户名需为 3–20 位'],
      [username, '📦'.repeat(7), '密码需为 8–64 个字符'],
      [username, 'a'.repeat(65), '密码需为 8–64 个字符'],
      [username, ' '.repeat(8), '密码不能全是空格'],
    ]) {
      await field('用户名').fill(name)
      await field('密码').fill(secret)
      await button('创建账号').click()
      await warning.filter({ hasText: error }).waitFor()
      assert.equal(await field('密码').inputValue(), secret)
    }
    assert.equal(signups.length, 0)
    await field('用户名').fill(username)
    await field('密码').fill(password)
    const register = page.waitForRequest((r) => r.url() === origin + '/api/auth/register')
    await button('创建账号').click()
    assert.deepEqual(Object.keys((await register).postDataJSON()).sort(), [
      'name',
      'password',
      'personal',
      'username',
    ])
    await page.locator('.entrypoint').waitFor()
    assert.deepEqual(signups, ['POST'])
    console.log('PASS  Registration boundaries and Unicode password length without silent truncation')
    const initial = await state()
    assert(initial.user.personal && !initial.demo && !initial.model)
    assert.equal(initial.quotes.length + initial.customers.length + initial.products.length, 0)
    await open('settings', '工作区设置')
    await page
      .locator('.qf-team')
      .getByText(/个人工作区/)
      .waitFor()
    assert.equal(await button('邀请成员').count(), 0)
    assert.equal(await page.getByText('团队成员').count(), 0)
    await open('channels', '渠道接入')
    await button('复制工作区 ID').waitFor()
    await open('customers', '客户管理')
    await button('新增客户').click()
    await field('客户名称').fill('花间咖啡')
    await button('保存').click()
    await dialog.waitFor({ state: 'detached' })
    await open('products', '商品中心')
    await button('新增商品').click()
    await field('商品名称').fill('白色礼品盒（小号）')
    await field('商品编码 SKU').fill('BX-02')
    await field('库存数量').fill('95')
    await field('第1档单价').fill('5.20')
    await button('保存').click()
    await dialog.waitFor({ state: 'detached' })
    await open('home', '今天想给谁报价？')
    await field('客户询价').fill('要一百个小号礼品盒白色的多少钱')
    await button('解析询价').click()
    assert.match(await page.locator('p.reply').innerText(), /520/)
    await button('保存草稿').click()
    await page.waitForURL(/#quote\/QT-\d+$/)
    await button('确认报价').waitFor()
    assert.equal(await page.getByRole('link', { name: '导出 Excel' }).count(), 0)
    assert.equal(await page.getByText(/提交|复核|审核|制单人/).count(), 0)
    const draft = (await state()).quotes[0]
    const actions = []
    page.on('request', (r) => {
      if (r.url() === origin + '/api/quotes' && r.method() === 'POST') actions.push(r.postDataJSON().action)
    })
    await button('确认报价').click()
    await dialog.getByText(/库存仅/).waitFor()
    const approve = button('确认正式报价')
    assert(await approve.isDisabled())
    await narrow()
    await shot('personal-risk')
    await field('已核实以上风险，同意本次报价').check()
    await approve.click()
    await page.locator('.titleline').getByText('已确认').waitFor()
    assert.deepEqual(actions, ['confirm'])
    const result = await state()
    const q = result.quotes[0]
    assert.equal(q.status, 'approved')
    assert.equal(q.total, 52000)
    assert(!q.submittedBy && !q.reviewedBy)
    assert.equal(q.authorId, initial.user.id)
    assert(!result.agenda.some((r) => r.kind === 'review'))
    assert.equal(result.logs[0].action, '本人确认报价')
    assert.equal(result.logs[0].actorId, initial.user.id)
    const download = page.waitForEvent('download')
    await page.getByRole('link', { name: '导出 Excel' }).click()
    const file = await download
    assert.match(file.suggestedFilename(), /\.xlsx$/)
    assert.equal(await file.failure(), null)
    console.log(
      'PASS  Three-field personal registration, risk acknowledgement, single confirmation and Excel export'
    )

    await page.goto('about:blank')
    await restartServer()
    const login = async () => {
      await page.goto(origin)
      await field('用户名').fill(username)
      await field('密码').fill(password)
      await button('登录').click()
      await page.locator('.entrypoint').waitFor()
    }
    await login()
    await open('quote/' + q.id, '报价详情')
    await page.getByRole('link', { name: '导出 Excel' }).waitFor()
    const restored = await state()
    assert(restored.user.personal && restored.user.id === initial.user.id)
    assert.deepEqual(restored.quotes[0], q)
    await shot('personal-approved')
    console.log(
      'PASS  Cold restart preserves personal workspace, confirmed quote, identity and authorization'
    )

    await page.goto('about:blank')
    await seedTeam(initial.user.teamId, (w) => {
      for (const id of ['QT-9001', 'QT-9002']) {
        w.quotes.push({
          ...draft,
          id,
          status: 'pending',
          submittedBy: initial.user.id,
          submitterName: initial.user.name,
        })
      }
    })
    await login()
    await open('today/review', '今日待办')
    const rows = page.locator('.qf-agenda-row').filter({ hasText: '待确认' })
    assert.equal(await rows.count(), 2)
    await rows.first().click()
    await button('退回').click()
    await button('确认退回草稿').click()
    await page.locator('.titleline').getByText('草稿').waitFor()
    await open('today/review', '今日待办')
    await rows.click()
    await button('确认报价').click()
    await field('已核实以上风险，同意本次报价').check()
    await approve.click()
    await page.locator('.titleline').getByText('已确认').waitFor()
    assert.deepEqual(actions, ['confirm', 'reject', 'confirm'])
    const migrated = (await state()).quotes.filter((r) => r.id !== q.id)
    assert.deepEqual(migrated.map((r) => r.status).sort(), ['approved', 'draft'])
    console.log('PASS  Legacy personal pending quotes can be returned to draft or confirmed directly')
  }
)
