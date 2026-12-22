// Run with node web/smoke.mjs after building both the UI and the Windows server.
// Uses an isolated temporary workspace and Chrome's disposable browser context.
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { existsSync } from 'node:fs'
import { mkdtemp, readFile, rm } from 'node:fs/promises'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { basename, dirname, join, resolve } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { chromium } from 'playwright-core'
import { verifyAccounts } from './team-smoke.mjs'

const root = fileURLToPath(new URL('../', import.meta.url))
const binary = process.env.QF_SMOKE_BINARY
  ? resolve(root, process.env.QF_SMOKE_BINARY)
  : ['QuoteFlow.exe', '.tools/dev.exe'].map((file) => join(root, file)).find(existsSync)
assert(
  binary && existsSync(join(process.env.QF_SMOKE_ROOT || root, 'web/dist/index.html')),
  'Build QuoteFlow.exe and web/dist first'
)
const probe = createServer().listen(0, '127.0.0.1')
await once(probe, 'listening')
const { port } = probe.address()
await new Promise((resolve) => probe.close(resolve))
const origin = 'http://127.0.0.1:' + port
const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !/^QUOTEFLOW_/i.test(key)))
const tempRoot = resolve(tmpdir())
const dir = await mkdtemp(join(tempRoot, 'quoteflow-smoke-'))
env.QUOTEFLOW_DATA = join(dir, 'test.json')
env.QUOTEFLOW_PORT = String(port)
let server, browser
try {
  server = spawn(binary, [], {
    env,
    cwd: process.env.QF_SMOKE_ROOT || root,
    windowsHide: true,
    stdio: 'inherit',
  })
  await once(server, 'spawn')
  for (let i = 0; i < 80; i++) {
    if (server.exitCode !== null) throw Error('Test server exited with ' + server.exitCode)
    if (existsSync(env.QUOTEFLOW_DATA) && (await fetch(origin + '/api/health').catch(() => null))?.ok) break
    if (i === 79) throw Error('Isolated server did not start')
    await delay(125)
  }
  browser = await chromium.launch({ channel: 'chrome', headless: true, env })
  const page = await browser.newPage({ acceptDownloads: true, viewport: { width: 1440, height: 1000 } })
  page.setDefaultTimeout(8000)
  const errors = []
  page.on('pageerror', (e) => errors.push(e.message))
  const button = (name) => page.getByRole('button', { name, exact: true })
  const see = (text, container = page) => container.getByText(text, { exact: true }).first().waitFor()
  const open = async (hash, title) => {
    await page.goto(origin + '/#' + hash)
    await page.getByRole('heading', { name: title, exact: true }).waitFor()
  }
  const analyze = async (message) => {
    await page.locator('.composer textarea').fill(message)
    await button('解析询价').click()
    await page.locator('.bubble').filter({ hasText: message }).last().waitFor()
  }
  const save = async (amount) => {
    await button('保存草稿').click()
    await page.waitForURL(/#quote\/QT-\d+$/)
    await see(amount, page.locator('.paper .total'))
  }
  const step = async (action, status) => {
    await button(action).click()
    const confirm = button('确认' + action)
    if (action === '审核通过') {
      await confirm.waitFor()
      assert(await confirm.isDisabled(), 'approval should require acknowledgement')
      await page.getByRole('dialog').getByRole('checkbox').check()
    }
    await confirm.click()
    await see(status, page.locator('.titleline'))
  }
  const current = async () =>
    (await (await page.request.get(origin + '/api/state')).json()).quotes.find((q) => q.id === 'QT-1026')

  await page.goto(origin + '/#home')
  await button('进入演示工作区').click()
  await see('今天想给谁报价？')
  await button('填入示例').click()
  await button('解析询价').click()
  await see('智能改单', page.locator('main'))
  await page.locator('.sheet .warning').filter({ hasText: '120.00' }).waitFor()
  assert.equal((await current()).version, 1)
  await open('eval', '评测中心')
  {
    let livePosts = 0
    page.on('request', (request) => {
      if (request.url() === origin + '/api/compare' && request.postDataJSON().live) livePosts++
    })
    await button('运行模拟对照').click()
    const report = page.locator('.comparison-report[data-mode="scripted"]')
    await report.waitFor()
    assert.equal(await report.locator('.comparison-case').count(), 8)
    await report.locator('.comparison-case summary').first().click()
    await report.locator('.compare-details').first().waitFor()
    await button('真实模型对照').click()
    await page
      .getByRole('dialog')
      .getByText(/前往工作区设置/)
      .waitFor()
    await button('取消').click()
    assert.equal(livePosts, 0)
    const compared = (await (await page.request.get(origin + '/api/traces?operation=compare')).json())
      .items[0]
    assert.equal(compared.modelCalls, 0)
    await open('logs/' + compared.id, '轨迹详情')
    await page.reload()
    await report.waitFor()
    assert.equal(await report.locator('.comparison-case').count(), 8)
    if (process.env.QF_SHOTS)
      await page.screenshot({ animations: 'disabled', path: join(process.env.QF_SHOTS, 'compare-v4.png') })
    console.log('PASS  Paired comparison, persisted cases and live consent boundary')
  }
  await open('eval', '评测中心')
  await button('运行离线评测').click()
  await page.locator('.evaluation tbody tr').first().waitFor()
  assert((await page.locator('.evaluation tbody tr').count()) >= 100)
  await page.locator('.trajectory summary').click()
  assert.equal(await page.locator('.trajectory-case').count(), 20)
  await page.locator('.trajectory-case').filter({ hasText: 'repeat_tool' }).first().waitFor()
  if (process.env.QF_SHOTS)
    await page.screenshot({ animations: 'disabled', path: join(process.env.QF_SHOTS, 'eval-v3.png') })
  await button('只看未通过的轨迹用例').click()
  await see('没有未通过的轨迹用例')
  await page.locator('.trajectory summary').click()
  await page.getByRole('checkbox').check()
  await see('没有符合条件的用例')
  const pastEvaluation = (await (await page.request.get(origin + '/api/traces?operation=eval')).json())
    .items[0]
  await open('logs/' + pastEvaluation.id, '轨迹详情')
  await page.reload()
  await page.locator('.trajectory summary').click()
  assert.equal(await page.locator('.trajectory-case').count(), 20)
  console.log('PASS  Home composer and offline evaluation')

  await open('new', '智能询价')
  await analyze('牛皮纸袋500个，白色礼品盒200个，下周五交货。')
  await page.locator('.sheet .warning').filter({ hasText: '规格' }).waitFor()
  await analyze('大号')
  await see('白色礼品盒（大号）', page.locator('.sheet'))
  await save('¥2,440.00')
  const [saved, clarified, firstTurn] = (await (await page.request.get(origin + '/api/state')).json()).logs
  const trace = async (id) => (await page.request.get(origin + '/api/traces/' + id)).json()
  assert.equal((await trace(saved.traceId)).parentTraceId, clarified.traceId)
  assert.equal((await trace(clarified.traceId)).parentTraceId, firstTurn.traceId)
  console.log('PASS  Clarification, multi-turn trace linkage and new draft')

  await open('new/QT-1026', '智能改单')
  const initial = await current()
  await analyze('如果牛皮纸袋改成300个多少钱？')
  await see('价格试算')
  await see('¥2,160.00', page.locator('.addline'))
  assert.equal(await button('保存草稿').count(), 0)
  await button('返回编辑').click()
  await see('¥2,440.00', page.locator('.addline'))
  assert.deepEqual(await current(), initial)
  await analyze('纸袋改成3700个吧，盒子先不要了，价格还是按昨天的算吧。另外这周不用催我，下周三我联系你。')
  const reply = await page.locator('p.reply').innerText()
  assert(reply.includes('3700') && reply.includes('盒子') && reply.includes('下周三等您联系'))
  assert(!/整行|删除|最近一次|BX-01|7,?400|2\.00/.test(reply))
  assert((await page.locator('.addline').innerText()).includes('暂估合计'))
  await page.evaluate(() => {
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: {
        writeText: async (text) => {
          window.testClipboard = text
        },
      },
    })
  })
  await button('复制').click()
  assert.equal(await page.evaluate(() => window.testClipboard), reply)
  const review = await page.getByRole('region', { name: '价格核对' }).innerText()
  assert(review.includes('仅供参考') && review.includes('QT-1026') && review.includes('QT-1016'))
  assert.deepEqual(await current(), initial)
  console.log('PASS  Date-specific price lookup, customer reply and private references')
  await open('home', '今天想给谁报价？')
  await open('new/QT-1026', '智能改单')
  await analyze('纸袋改成300个吧，盒子先不要了，价格还是按原单价算吧。另外这周不用催我，下周三我联系你。')
  await page.locator('.sheet .warning').filter({ hasText: '120.00' }).waitFor()
  await save('¥600.00')
  assert.equal((await current()).version, 2)
  await step('提交审核', '待审核')
  await step('审核通过', '已审核')
  const [file] = await Promise.all([
    page.waitForEvent('download'),
    page.getByRole('link', { name: '导出 Excel' }).click(),
  ])
  assert.equal(file.suggestedFilename(), 'QT-1026-v2.xlsx')
  assert.equal((await readFile(await file.path())).subarray(0, 2).toString(), 'PK')
  await step('标记已发送', '已报价')
  const marked = await current()
  assert(marked.awaitCustomer && marked.sentAt.endsWith('+08:00') && marked.followUp)
  await see('等待客户主动联系，仅作内部提醒')
  await open('follow', '跟进日程')
  const reminder = page.locator('.task').filter({ has: page.locator('a[href="#quote/QT-1026"]') })
  await reminder.getByText('等客户联系 · 仅内部提醒').waitFor()
  await reminder.locator('.due').click()
  assert(await page.getByRole('dialog').getByRole('checkbox').isChecked())
  await page.keyboard.press('Escape')
  await reminder.locator('a').click()
  await button('标记已成交').waitFor()
  await step('标记已成交', '已成交')
  const closed = await current()
  assert.deepEqual([closed.status, closed.total, closed.followUp], ['won', 60000, ''])
  console.log('PASS  Simulation, revision, discount review, Excel download and close')

  if (process.env.QF_SHOTS) await page.locator('.toast').waitFor({ state: 'hidden' })
  const runs = (await (await page.request.get(origin + '/api/traces?operation=analyze')).json()).items
  const source = runs.find((run) => run.quoteId === 'QT-1026' && run.totalFen === 740000)
  assert(source)
  await open('logs', '运行记录')
  await page.getByLabel('操作类型').selectOption('analyze')
  await page.getByLabel('运行状态').selectOption('success')
  await page.getByLabel('搜索轨迹').fill(source.id)
  const entry = page.locator('.run-entry[data-trace-id="' + source.id + '"]')
  await entry.waitFor()
  if (process.env.QF_SHOTS)
    await page.screenshot({ animations: 'disabled', path: join(process.env.QF_SHOTS, 'runs-v3.png') })
  await entry.click()
  await page.locator('.run-span').first().waitFor()
  assert((await page.locator('.run-span').count()) >= 6)
  if (process.env.QF_SHOTS)
    await page.screenshot({
      animations: 'disabled',
      path: join(process.env.QF_SHOTS, 'timeline-v3.png'),
      fullPage: true,
    })
  const [out] = await Promise.all([page.waitForEvent('download'), button('导出 JSON').click()])
  const exported = JSON.parse(await readFile(await out.path(), 'utf8'))
  assert.equal(exported.id, source.id)
  assert.equal(exported.operation, 'analyze')
  assert(exported.spans.some((s) => s.name === 'dated_price'))
  for (const key of ['actorId', 'quoteId', 'customerId', 'totalFen', 'parentTraceId'])
    assert(!(key in exported))
  await page.reload()
  await page.locator('.run-span').first().waitFor()
  await page.setViewportSize({ width: 390, height: 844 })
  if (process.env.QF_SHOTS)
    await page.screenshot({
      animations: 'disabled',
      path: join(process.env.QF_SHOTS, 'mobile-v3.png'),
      fullPage: true,
    })
  await page.waitForFunction(() => document.documentElement.scrollWidth <= innerWidth)
  assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
  await page.setViewportSize({ width: 1440, height: 1000 })
  await page.getByRole('link', { name: '返回运行记录' }).click()
  await button('业务日志').click()
  await page.locator('.logs details').filter({ hasText: '纸袋改成3700个' }).first().locator('summary').click()
  await page
    .locator('.logs details[open]')
    .getByText(/纸袋改成3700个/)
    .first()
    .waitFor()
  console.log('PASS  Query, reload, mobile layout, business logs and redacted trace export')
  await open('manual', '手动报价')
  await page.getByLabel('添加商品').selectOption('BG-01')
  await page.getByLabel('牛皮纸袋数量').fill('300')
  await see('¥720.00', page.locator('.addline'))
  await save('¥720.00')
  console.log('PASS  Manual quote and tier pricing')

  // Keep this browser check offline. Backend tests cover the provider exchange.
  const testKey = 'placeholder-not-a-real-key'
  const rejected = {
    passed: false,
    requests: 3,
    status: 200,
    durationMs: 1500,
    tools: ['search_products', 'propose', 'propose'],
    message: '提案数量或单位与客户原文不符。',
    code: 'quantity',
    retry: '提案引用的内容与客户原文不符。',
  }
  let submitted
  await page.route('**/api/deepseek', async (route) => {
    const post = route.request().method() === 'POST'
    if (post) submitted = route.request().postDataJSON()
    await route.fulfill({ json: { active: false, checking: false, last: post ? rejected : null } })
  })
  await open('settings', '工作区设置')
  const keyField = page.getByLabel('DeepSeek API Key')
  assert.equal(await keyField.getAttribute('type'), 'password')
  await keyField.fill(testKey)
  await button('仅测试一次').click()
  const report = page.locator('section.settings [role=status]')
  await see(rejected.message, report)
  assert.deepEqual(submitted, { key: testKey, enable: false })
  assert.equal(await keyField.inputValue(), '')
  const summary = await report.innerText()
  assert(summary.includes('search_products → propose → propose'))
  assert(summary.includes(rejected.retry) && summary.includes('HTTP 200') && summary.includes('quantity'))
  assert(!summary.includes(testKey))
  assert.deepEqual(errors, [])
  console.log('PASS  DeepSeek failure details, correction trace and password clearing')
  await verifyAccounts(browser, origin)
} finally {
  await browser?.close().catch(() => {})
  if (server?.pid && server.exitCode === null && server.signalCode === null) {
    const ended = once(server, 'exit')
    server.kill()
    await ended
  }
  assert.equal(dirname(dir), tempRoot)
  assert.match(basename(dir), /^quoteflow-smoke-[A-Za-z0-9]{6}$/)
  await rm(dir, { recursive: true, force: true, maxRetries: 3 })
}
