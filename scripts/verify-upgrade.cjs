// Local build verification only. Never launch the product in its regular profile.
const assert = require('node:assert/strict')
const { spawn } = require('node:child_process')
const { randomUUID } = require('node:crypto')
const fs = require('node:fs')
const net = require('node:net')
const os = require('node:os')
const path = require('node:path')
const { setTimeout: delay } = require('node:timers/promises')
const { chromium } = require('../web/node_modules/playwright-core')

const inquiry = '要一百个小号礼品盒白色的多少钱'
const username = 'upgrade.sales'
const button = (page, name) => page.getByRole('button', { name, exact: true })
const field = (page, name) => page.getByLabel(name, { exact: true })
const navigate = (page, hash) =>
  page.evaluate((hash) => {
    location.hash = hash
  }, hash)

async function read(page, resource) {
  return page.evaluate(async (resource) => {
    const res = await fetch('/api/' + resource)
    if (!res.ok) throw Error('HTTP ' + res.status + ' reading ' + resource)
    return res.json()
  }, resource)
}

async function createDraft(page, record) {
  await button(page, '注册账号').click()
  await field(page, '姓名').fill('升级验收')
  await field(page, '用户名').fill(record.username || username)
  await field(page, '密码').fill(record.password)
  await button(page, '创建账号').click()
  await page.locator('.entrypoint').waitFor()
  const initial = await read(page, 'state')
  assert(initial.user.personal && !initial.model && !initial.demo)
  assert.equal(initial.user.username, record.username || username)
  assert.equal(initial.quotes.length + initial.customers.length + initial.products.length, 0)
  await navigate(page, 'customers')
  await button(page, '新增客户').click()
  await field(page, '客户名称').fill('升级测试客户')
  await button(page, '保存').click()
  await page.locator('dialog').waitFor({ state: 'detached' })
  await navigate(page, 'products')
  await button(page, '新增商品').click()
  await field(page, '商品名称').fill('白色礼品盒（小号）')
  await field(page, '商品编码 SKU').fill('BX-02')
  await field(page, '库存数量').fill('95')
  await field(page, '第1档单价').fill('5.20')
  await button(page, '保存').click()
  await page.locator('dialog').waitFor({ state: 'detached' })
  await navigate(page, 'home')
  await field(page, '客户询价').fill(inquiry)
  await button(page, '解析询价').click()
  assert.match(await page.locator('p.reply').innerText(), /合计 520 元/)
  const recent = await read(page, 'inquiries')
  record.trace = recent.items[0].traceId
  assert.match(record.trace, /^[a-f0-9]{32}$/)
  await button(page, '保存草稿').click()
  await page.waitForURL(/#quote\/QT-\d+$/)
  await button(page, '确认报价').waitFor()
  const state = await read(page, 'state')
  record.account = state.user.id
  record.team = state.user.teamId
  record.customer = state.customers[0].id
  record.product = state.products[0].id
  record.quote = state.quotes[0].id
  record.sentences = []
  record.status = 'draft'
}

async function verifyData(page, record) {
  const state = await read(page, 'state')
  assert(state.user.personal && !state.model && !state.demo)
  assert.equal(state.user.id, record.account)
  assert.equal(state.user.teamId, record.team)
  assert.equal(state.customers.length, 1)
  assert.equal(state.customers[0].id, record.customer)
  assert.equal(state.products.length, 1)
  assert.equal(state.products[0].id, record.product)
  assert.equal(state.quotes.length, 1)
  const q = state.quotes[0]
  assert.equal(q.id, record.quote)
  assert.equal(q.total, 52000)
  assert.equal(q.status, record.status)
  assert.equal(q.authorId, record.account)
  assert.equal((state.messages || []).length, record.sentences.length)
  for (const text of record.sentences) {
    assert(state.messages.some((m) => m.text === text && m.customerId === record.customer && !m.connected))
  }
  const trace = await read(page, 'traces/' + record.trace)
  assert.equal(trace.status, 'success')
  assert.equal(trace.totalFen, 52000)
  assert.equal(trace.modelCalls, 0)
  assert(trace.spans.length)
}

async function verifyAndWrite(page, record, version) {
  await field(page, '用户名').fill(record.username || username)
  await field(page, '密码').fill(record.password)
  await button(page, '登录').click()
  await page.locator('.entrypoint').waitFor()
  await verifyData(page, record)
  await navigate(page, 'quote/' + record.quote)
  if (record.status === 'draft') {
    await button(page, '确认报价').click()
    await page
      .getByRole('dialog')
      .getByText(/库存仅/)
      .waitFor()
    const approve = button(page, '确认正式报价')
    assert(await approve.isDisabled())
    await field(page, '已核实以上风险，同意本次报价').check()
    await approve.click()
    record.status = 'approved'
  }
  await page.getByRole('link', { name: '导出 Excel' }).waitFor()
  if (record.version !== version) {
    const text = '升级核对记录 ' + version
    await navigate(page, 'inbox')
    await button(page, '录入消息').click()
    const dialog = page.getByRole('dialog')
    await dialog.getByLabel('归属客户').selectOption(record.customer)
    await dialog.getByLabel('消息来源').selectOption('phone')
    await dialog.getByLabel('消息正文').fill(text)
    await button(page, '确认录入').click()
    await page.locator('.inbox-text').filter({ hasText: text }).waitFor()
    record.sentences.push(text)
  }
}

async function waitFor(message, fn, timeout = 30000) {
  const until = Date.now() + timeout
  do {
    const result = await fn()
    if (result) return result
    await delay(150)
  } while (Date.now() < until)
  throw Error(message)
}

function isolatedEnv(folder) {
  const env = {}
  for (const [name, value] of Object.entries(process.env)) {
    if (/^(systemroot|windir|path|programdata|systemdrive|comspec)$/i.test(name)) env[name] = value
  }
  for (const key of ['APPDATA', 'LOCALAPPDATA', 'USERPROFILE', 'TEMP', 'TMP']) {
    env[key] = path.join(folder, key)
    fs.mkdirSync(env[key], { recursive: true })
  }
  return env
}

async function launch(folder, exe, version) {
  assert.match(version, /^\d+\.\d+\.\d+$/)
  assert(path.isAbsolute(exe) && path.basename(exe) === 'QuoteFlow.exe' && fs.statSync(exe).isFile())
  const profile = path.join(folder, 'fresh')
  const saved = path.join(folder, 'fixture.json')
  const first = !fs.existsSync(saved)
  if (first) {
    assert(!fs.existsSync(profile), 'Use an empty upgrade test profile')
    fs.mkdirSync(profile)
  }
  assert.equal(fs.realpathSync(profile), profile)
  const record = first ? { password: randomUUID() } : JSON.parse(fs.readFileSync(saved, 'utf8'))
  // Exercise both former limits on a real old build, then retain the exact
  // credentials for upgrade and cold-start login.
  if (first && version === '0.34.0') {
    record.username = username.padEnd(40, 'x')
    record.password = randomUUID().repeat(4).slice(0, 128)
  }
  const listener = net.createServer()
  await new Promise((resolve, reject) => listener.once('error', reject).listen(0, '127.0.0.1', resolve))
  const port = listener.address().port
  await new Promise((resolve) => listener.close(resolve))
  const debug = 'http://127.0.0.1:' + port
  const proc = spawn(
    exe,
    [
      '--qf-smoke',
      '--user-data-dir=' + profile,
      '--remote-debugging-address=127.0.0.1',
      '--remote-debugging-port=' + port,
      '--disable-background-networking',
    ],
    { cwd: path.dirname(exe), windowsHide: true, stdio: 'ignore', env: isolatedEnv(folder) },
  )
  let failure, browser, page
  proc.once('error', (error) => {
    failure = error
  })
  const ended = () => proc.exitCode !== null || proc.signalCode !== null
  try {
    const ws = await waitFor('No test endpoint for this isolated profile', async () => {
      if (failure) throw failure
      assert(!ended(), 'Test application exited early')
      const response = await fetch(debug + '/json/version', {
        redirect: 'error',
        signal: AbortSignal.timeout(1000),
      }).catch(() => null)
      if (response?.ok) return (await response.json()).webSocketDebuggerUrl
    })
    assert(ws.startsWith('ws://127.0.0.1:' + port + '/devtools/browser/'))
    // Electron can create the window in a separate in-memory partition.
    // Connect only after it is listed, or Chromium may attach to an empty context.
    await waitFor('No local application target', async () => {
      const endpoint = 'http://' + new URL(ws).host + '/json/list'
      const response = await fetch(endpoint, { redirect: 'error', signal: AbortSignal.timeout(1000) }).catch(
        () => null,
      )
      if (!response?.ok) return false
      return (await response.json()).some(
        (p) => p.type === 'page' && /^http:\/\/127\.0\.0\.1:\d+\//.test(p.url),
      )
    })
    browser = await chromium.connectOverCDP(ws, { timeout: 25000, noDefaults: true })
    page = await waitFor('No loopback window', () =>
      browser
        .contexts()
        .flatMap((c) => c.pages())
        .find((p) => /^http:\/\/127\.0\.0\.1:\d+\//.test(p.url())),
    )
    page.setDefaultTimeout(15000)
    await button(page, '注册账号').waitFor()
    const status = await page.evaluate(() => window.quoteFlowDesktop.status())
    assert(status.ok && status.data.runtime === 'ready')
    assert.equal(status.data.version, version)
    assert.equal((await read(page, 'health')).version, version)
    assert.equal((await read(page, 'auth')).user, null)
    assert(fs.existsSync(path.join(profile, 'workspace', 'workspace.json')))
    if (first) await createDraft(page, record)
    else await verifyAndWrite(page, record, version)
    await verifyData(page, record)
    await page.evaluate(() => {
      setTimeout(() => window.close(), 0)
    })
    await waitFor('Test application did not shut down', ended)
    assert.equal(proc.exitCode, 0)
    const log = fs.readFileSync(path.join(profile, 'logs', 'desktop.log'), 'utf8')
    assert(log.includes('desktop event=starting version=' + version))
    assert(log.includes('trace_id=' + record.trace))
    assert(!log.includes(record.password) && !log.includes(inquiry) && !/model_calls=[1-9]/.test(log))
    const phase = first ? 'create' : record.version === version ? 'restart' : 'upgrade'
    record.version = version
    fs.writeFileSync(saved, JSON.stringify(record), { mode: 0o600 })
    console.log(
      'PASS ' +
        phase +
        ' ' +
        version +
        ' offline, CNY 520 ' +
        record.status +
        ', original trace, ' +
        record.sentences.length +
        ' manual messages, clean shutdown',
    )
  } finally {
    if (page && !page.isClosed() && !ended()) await page.close().catch(() => {})
    if (browser?.isConnected()) await browser.close()
    if (!ended() && proc.pid) {
      const closed = await waitFor('Test application still active', ended, 5000).catch(() => false)
      if (!closed) proc.unref()
    }
  }
}

async function main() {
  const args = process.argv.slice(2)
  const installed = args[0] === '--installed'
  if (installed) args.shift()
  const folder = fs.realpathSync(args.shift())
  assert.equal(path.dirname(folder), fs.realpathSync(os.tmpdir()))
  assert.match(path.basename(folder), /^qf-upgrade-[a-f0-9]{32}$/)
  if (installed) {
    assert.equal(args.length, 2)
    return launch(folder, args[0], args[1])
  }
  assert(args.length >= 2)
  for (const version of [...args, args.at(-1)]) {
    await launch(folder, path.join(folder, version, 'app', 'QuoteFlow.exe'), version)
  }
}

main().catch((error) => {
  console.error(error.stack || error)
  process.exitCode = 1
})
