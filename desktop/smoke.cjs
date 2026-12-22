// Windows packaged-app smoke test. No hooks or Playwright code in the application bundle.
// QF_DESKTOP_EXE points to the unpacked QuoteFlow.exe. QF_DESKTOP_SHOTS is optional.
'use strict'
const assert = require('node:assert/strict')
const { spawn, execFileSync } = require('node:child_process')
const { randomUUID } = require('node:crypto')
const fs = require('node:fs')
const net = require('node:net')
const os = require('node:os')
const path = require('node:path')
const { setTimeout: delay } = require('node:timers/promises')
const { chromium } = require('../web/node_modules/playwright-core')

const exe = process.env.QF_DESKTOP_EXE
// A hosted runner starts with an empty module cache in the test profile.
// Allow time for CIM initialization, independent of the child exit deadline.
const hostedWindows = process.env.GITHUB_ACTIONS === 'true' && process.env.RUNNER_OS === 'Windows'
const powershell = hostedWindows ? 'pwsh.exe' : 'powershell.exe'
const shots = process.env.QF_DESKTOP_SHOTS
const version = require('./package.json').version
const username = 'desktop.sales'
const password = randomUUID()
const inquiry = '要一百个小号礼品盒白色的多少钱'

async function waitFor(message, check, timeout = 15000) {
  const until = Date.now() + timeout
  do {
    const value = await check()
    if (value) return value
    await delay(100)
  } while (Date.now() < until)
  throw Error(message)
}

async function localPort() {
  const server = net.createServer()
  await new Promise((resolve, reject) => server.once('error', reject).listen(0, '127.0.0.1', resolve))
  const port = server.address().port
  await new Promise((resolve) => server.close(resolve))
  return port
}

function isolatedEnvironment(profile) {
  const env = {}
  for (const [key, value] of Object.entries(process.env)) {
    if (
      /^(systemroot|windir|path|temp|tmp|userprofile|programdata|homedrive|homepath|systemdrive|comspec)$/i.test(
        key,
      )
    )
      env[key] = value
  }
  // A fallback profile must also stay inside the temporary directory.
  env.APPDATA = path.join(profile, 'roaming')
  env.LOCALAPPDATA = path.join(profile, 'local')
  fs.mkdirSync(env.APPDATA, { recursive: true })
  fs.mkdirSync(env.LOCALAPPDATA, { recursive: true })
  return env
}

function runtimePID(parent) {
  assert(Number.isSafeInteger(parent) && parent > 0)
  const filter = 'ParentProcessId=' + parent + " AND Name='quoteflow-runtime.exe'"
  const result = execFileSync(
    powershell,
    [
      '-NoProfile',
      '-NonInteractive',
      '-Command',
      '(Get-CimInstance Win32_Process -Filter "' + filter + '").ProcessId',
    ],
    { windowsHide: true, encoding: 'utf8', timeout: hostedWindows ? 60000 : 10000 },
  )
  assert.match(result.trim(), /^[1-9]\d*$/, 'Expected one child runtime for this Electron process')
  return Number(result.trim())
}

function checkedProfile(profile) {
  const target = fs.realpathSync(profile)
  assert.equal(path.dirname(target), fs.realpathSync(os.tmpdir()))
  assert.equal(path.basename(target), path.basename(profile))
  assert.match(path.basename(target), /^qf-desktop-[a-zA-Z0-9]{6}$/)
  return target
}

function interruptOwnedRuntime(profile, parent, runtime) {
  checkedProfile(profile)
  assert.equal(runtimePID(parent), runtime)
  // Pin this exact process before checking the launch chain. Never stop by process name.
  const script = `
    $ErrorActionPreference = "Stop"
    $child = Get-Process -Id ([int]$env:QF_CHILD)
    $null = $child.Handle
    $app = Get-CimInstance Win32_Process -Filter "ProcessId=$env:QF_PARENT AND ParentProcessId=$env:QF_RUNNER"
    $kernel = Get-CimInstance Win32_Process -Filter "ProcessId=$env:QF_CHILD AND ParentProcessId=$env:QF_PARENT"
    if ($app.ExecutablePath -ne $env:QF_APP -or $kernel.ExecutablePath -ne $env:QF_RUNTIME -or
        -not $app.CommandLine.Contains('--user-data-dir=' + $env:QF_PROFILE) -or
        -not $app.CommandLine.Contains('--qf-smoke') -or $child.HasExited) {
      throw "Refusing to interrupt an unverified process"
    }
    $child.Kill()
    if (-not $child.WaitForExit(5000)) { throw "Test runtime did not exit" }
  `
  execFileSync(powershell, ['-NoProfile', '-NonInteractive', '-Command', script], {
    env: {
      ...isolatedEnvironment(profile),
      QF_PROFILE: profile,
      QF_APP: exe,
      QF_RUNTIME: path.join(path.dirname(exe), 'resources', 'runtime', 'quoteflow-runtime.exe'),
      QF_CHILD: String(runtime),
      QF_PARENT: String(parent),
      QF_RUNNER: String(process.pid),
    },
    windowsHide: true,
    timeout: hostedWindows ? 90000 : 15000,
  })
}

function gone(pid) {
  try {
    process.kill(pid, 0) // signal 0 checks existence only
    return false
  } catch (error) {
    if (error.code !== 'ESRCH') throw error
    return true
  }
}

const button = (page, name) => page.getByRole('button', { name, exact: true })
const field = (page, name) => page.getByLabel(name, { exact: true })
const navigate = (page, hash) =>
  page.evaluate((hash) => {
    location.hash = hash
  }, hash)

async function read(page, resource) {
  return page.evaluate(async (resource) => {
    const response = await fetch('/api/' + resource)
    if (!response.ok) throw Error(resource + ' returned HTTP ' + response.status)
    return response.json()
  }, resource)
}

async function shot(page, name) {
  if (!shots) return
  await page.locator('.toast').waitFor({ state: 'hidden' })
  await page.screenshot({ path: path.join(shots, name + '.png'), animations: 'disabled' })
}

async function checkDesktopControls(page) {
  assert(await button(page, '后退').isDisabled())
  assert(await button(page, '前进').isDisabled())
  await button(page, '桌面端信息').click()
  const info = page.getByRole('dialog', { name: '桌面端信息' })
  await info.getByText('QuoteFlow ' + version, { exact: true }).waitFor()
  await info.getByText(/本地运行/).waitFor()
  assert(await button(info, '打开日志目录').isEnabled())
  await shot(page, 'desktop-info')
  await button(info, '关闭').click()
  await info.waitFor({ state: 'detached' })
  await navigate(page, 'customers')
  await button(page, '新增客户').waitFor()
  await button(page, '后退').click()
  await page.locator('.entrypoint').waitFor()
  await button(page, '前进').click()
  await button(page, '新增客户').waitFor()
  assert(await button(page, '前进').isDisabled())
}

async function checkReply(page) {
  const text = await page.locator('p.reply').innerText()
  assert.match(text, /100 个小号白色礼品盒/)
  assert.match(text, /单价 5\.20 元/)
  assert.match(text, /合计 520 元/)
  assert.doesNotMatch(text, /BX-02|整行删除|已整理/)
}

async function registerAndAnalyze(page) {
  await shot(page, 'desktop-login')
  await button(page, '注册账号').click()
  await page.getByRole('heading', { name: '注册个人账号' }).waitFor()
  assert.equal(await field(page, '工作区名称').count(), 0)
  await field(page, '姓名').fill('陈禾')
  await field(page, '用户名').fill(username)
  await field(page, '密码').fill(password)
  await button(page, '创建账号').click()
  await page.locator('.entrypoint').waitFor()
  const state = await read(page, 'state')
  assert.equal(state.user.personal, true)
  assert.equal(state.storage, '本地文件')
  assert.equal(state.model, '', 'Smoke test requires an offline workspace')
  assert.equal(state.quotes.length, 0)

  await checkDesktopControls(page)
  await button(page, '新增客户').click()
  await field(page, '客户名称').fill('山川文化')
  await button(page, '保存').click()
  await page.locator('dialog').waitFor({ state: 'detached' })
  await navigate(page, 'products')
  await button(page, '新增商品').click()
  await field(page, '商品名称').fill('白色礼品盒（小号）')
  await field(page, '商品编码 SKU').fill('BX-02')
  await field(page, '库存数量').fill('2000')
  await field(page, '第1档单价').fill('5.20')
  await button(page, '保存').click()
  await page.locator('dialog').waitFor({ state: 'detached' })
  await navigate(page, 'home')
  await field(page, '客户询价').fill(inquiry)
  await button(page, '解析询价').click()
  await checkReply(page)
  await shot(page, 'desktop-reply')

  const recent = await read(page, 'inquiries')
  assert.equal(recent.items.length, 1)
  const run = recent.items[0]
  assert.equal(run.message, inquiry)
  assert.equal(run.totalFen, 52000)
  assert.match(run.traceId, /^[a-f0-9]{32}$/)
  return { traceId: run.traceId, teamId: (await read(page, 'channels')).teamId }
}

async function loginAndRecover(page) {
  await field(page, '用户名').fill(username)
  await field(page, '密码').fill(password)
  await button(page, '登录').click()
  await page.locator('.entrypoint').waitFor()
  assert.equal((await read(page, 'state')).model, '')
  await button(page, '继续上次询价').click()
  await button(page, '恢复询价').click()
  await page.getByText(/已恢复解析成功时的内容/).waitFor()
  await checkReply(page)
}

async function verifyRecovery(page, traceId, reconnect) {
  await loginAndRecover(page)
  await reconnect()
  await loginAndRecover(page)
  await shot(page, 'desktop-restored')

  const runs = await read(page, 'traces?operation=analyze')
  assert.equal(runs.total, 1, 'Restoring a snapshot should not run another analysis')
  assert.equal(runs.items[0].id, traceId)
  const run = await read(page, 'traces/' + traceId)
  assert.equal(run.status, 'success')
  assert.equal(run.totalFen, 52000)
  assert.equal(run.modelCalls, 0)
  assert(run.spans.length > 0)
  await button(page, '保存草稿').click()
  await page.waitForURL(/#quote\/QT-\d+$/)
  assert.equal((await read(page, 'state')).quotes[0].total, 52000)
  assert.equal((await read(page, 'inquiries')).items.length, 0)
  await navigate(page, 'logs/' + traceId)
  await page.locator('.run-detail').getByText(traceId, { exact: true }).waitFor()
  await shot(page, 'desktop-trace')

  await navigate(page, 'board')
  await page.getByRole('heading', { name: '商机看板' }).waitFor()
  await page.getByRole('searchbox', { name: '搜索商机' }).fill('山川文化')
  const draft = page.locator('[data-stage="draft"] .qfb-card')
  await draft.waitFor()
  assert.match(await draft.innerText(), /¥520/)
  await shot(page, 'desktop-board')
  await draft.click()
  await button(page, '返回商机看板').click()
  await draft.waitFor()
  assert.equal(await page.getByRole('searchbox', { name: '搜索商机' }).inputValue(), '山川文化')
  console.log('PASS  Packaged board, saved draft and return from detail')

  await navigate(page, 'inbox')
  await button(page, '导入邮件').click()
  await field(page, '选择 EML 文件').setInputFiles(path.join(__dirname, '..', 'docs', 'sample-inquiry.eml'))
  await page.locator('.mail-sender').getByText('lin@example.com').waitFor()
  await button(page, '选择客户').click()
  const client = (await read(page, 'state')).customers[0].id
  await page.getByRole('dialog').getByLabel('归属客户').selectOption(client)
  await button(page, '确认录入').click()
  await page.locator('.inbox-body').waitFor()
  const msg = (await read(page, 'state')).messages[0]
  assert.equal(msg.status, 'open')
  await page.getByRole('link', { name: '查看提醒' }).click()
  await page.locator('.qf-agenda-row[href="#inbox/' + msg.id + '"]').waitFor()
  await shot(page, 'desktop-agenda')
  await page.locator('.qf-agenda-row[href="#inbox/' + msg.id + '"]').click()
  await button(page, '归档').click()
  await button(page, '恢复消息').waitFor()
  assert.equal((await read(page, 'state')).agenda.filter((x) => x.kind === 'message').length, 0)
  await navigate(page, 'stock')
  await page.getByRole('heading', { name: '库存管理', exact: true }).waitFor()
  assert.equal((await read(page, 'stock'))[0].available, 2000)
  await navigate(page, 'receivables')
  await page.getByText(/暂无未收款项/).waitFor()
  console.log('PASS  Packaged email intake, agenda refresh, stock and receivables')
  await navigate(page, 'settings')
  await button(page, '退出登录').click()
  await button(page, '注册账号').waitFor()
}

async function verifyChannelScope(page, team, sentinel) {
  const overview = await read(page, 'channels')
  assert.equal(overview.teamId, team)
  assert(overview.admin)
  const mail = overview.channels.find((c) => c.kind === 'email')
  assert(mail.configured && mail.account === 'qa@example.com')
  assert(!JSON.stringify(overview).includes(sentinel))
  await navigate(page, 'channels')
  await page.getByText('qa@example.com', { exact: true }).waitFor()
  assert(await button(page, '同步邮箱').isEnabled())
  assert.equal(await page.getByRole('region', { name: '微信客服模拟' }).count(), 0)
  await shot(page, 'desktop-mail-config')
  await navigate(page, 'settings')
  await button(page, '退出登录').click()
  await button(page, '进入演示工作区').click()
  await page.locator('.entrypoint').waitFor()
  await navigate(page, 'channels')
  await page.getByRole('region', { name: '微信客服模拟' }).waitFor()
  await button(page, '同步邮箱').waitFor()
  assert(await button(page, '同步邮箱').isDisabled())
  const demo = await read(page, 'channels')
  assert(demo.demo && !demo.admin && demo.channels.every((c) => !c.configured && !c.account))
  assert(!JSON.stringify(demo).includes(sentinel))
  await button(page, '填入示例询价').click()
  await button(page, '模拟客户来信').click()
  await button(page, '解析并核价').click()
  await checkReply(page)
  await page.getByText('微信模拟 · 本地规则').waitFor()
  await shot(page, 'desktop-wechat-lab')
  console.log('PASS  Packaged personal mailbox configuration, demo isolation and offline WeChat quote')
  await navigate(page, 'chats')
  const suggestion = page.locator('.desk-suggestion p')
  await suggestion.filter({ hasText: /520/ }).waitFor({ timeout: 12000 })
  await button(page, '采纳到草稿').click()
  await page.getByText('个人草稿已保存', { exact: true }).waitFor()
  assert.equal(await page.getByLabel('模拟回复草稿').inputValue(), await suggestion.innerText())
  assert.equal(await page.locator('.desk-dialog .outgoing').count(), 0)
  const prepare = button(page, '保存到模拟会话并核对')
  await prepare.waitFor()
  assert(await prepare.evaluate((el) => el.getBoundingClientRect().bottom <= innerHeight), 'composer below window')
  await shot(page, 'desktop-workbench')
  await navigate(page, 'customers')
  await button(page, '木禾生活').click()
  await page.getByRole('heading', { name: '木禾生活', exact: true }).waitFor()
  assert.equal(await page.locator('.qfc-lines tbody tr').count(), 2)
  await shot(page, 'desktop-customer-split')
  console.log('PASS  Packaged workbench received an offline suggestion, saved a private draft and opened multi-product customer details')
  const msg = (await read(page, 'state')).messages.find(m=>m.channel==='wechat_lab' && m.customerId==='c01')
  assert(msg?.id)
  await button(page, '客户记忆').click()
  await page.getByLabel('选择客户偏好').selectOption({label:'报价注明交期'})
  await button(page,'确认添加').click()
  await button(page,'关联原话').click()
  await page.locator('.pref-options button').filter({hasText:msg.text}).click()
  await button(page,'确认关联').click()
  await page.getByRole('link',{name:'定位原话'}).click()
  const panel = page.locator('.desk-dialog')
  const back = panel.getByRole('link',{name:'返回客户记忆'})
  await back.waitFor()
  assert.equal(new URL(page.url()).hash, '#chats/'+(msg.threadId || 'lab-'+msg.customerId)+'/'+msg.id+'/memory')
  assert.equal(await panel.locator('.chat-bubble[aria-pressed=true]').getAttribute('data-message-id'),msg.id)
  assert.equal(await panel.getByLabel('模拟回复草稿').count(),0)
  await shot(page,'desktop-memory-origin')
  await back.click()
  await button(page,'解除关联').waitFor()
  console.log('PASS  Packaged memory opens the exact source read-only and returns to the customer')
}

async function exercise(profile, scenario, channelEnv = {}) {
  // Bind CDP only for this test process, without injecting a loader into packaged Electron.
  const debug = 'http://127.0.0.1:' + (await localPort())
  const proc = spawn(
    exe,
    [
      '--qf-smoke',
      '--user-data-dir=' + profile,
      '--remote-debugging-address=127.0.0.1',
      '--remote-debugging-port=' + new URL(debug).port,
    ],
    {
      cwd: path.dirname(exe),
      env: { ...isolatedEnvironment(profile), ...channelEnv },
      windowsHide: true,
      stdio: 'ignore',
    },
  )
  let failure,
    browser,
    pid,
    page,
    verified = false
  proc.once('error', (error) => {
    failure = error
  })
  const ended = () => proc.exitCode !== null || proc.signalCode !== null
  try {
    const ws = await waitFor('No CDP endpoint on the temporary profile', async () => {
      if (failure) throw failure
      assert(!ended(), 'Electron exited before ready')
      const result = await fetch(debug + '/json/version', { signal: AbortSignal.timeout(800) }).catch(
        () => null,
      )
      if (result?.ok) return (await result.json()).webSocketDebuggerUrl
    })
    assert(ws.startsWith(debug.replace('http:', 'ws:') + '/devtools/browser/'))
    await waitFor('No loopback target', async () =>
      (await (await fetch(debug + '/json/list')).json()).find(
        ({ type, url }) => type === 'page' && /^http:\/\/127\.0\.0\.1:\d+\//.test(url),
      ),
    )
    browser = await chromium.connectOverCDP(ws, { timeout: 10000, noDefaults: true })
    page = await waitFor('No local QuoteFlow window', () =>
      browser
        .contexts()
        .flatMap((c) => c.pages())
        .find((p) => /^http:\/\/127\.0\.0\.1:\d+\//.test(p.url())),
    )
    page.setDefaultTimeout(10000)
    const errors = []
    page.on('pageerror', (error) => errors.push(error.name))
    async function verifyWindow() {
      await page.locator('.desktop-bar').waitFor()
      await page.waitForFunction(
        async () => (await window.quoteFlowDesktop?.status())?.data?.runtime === 'ready',
      )
      const status = await page.evaluate(() => window.quoteFlowDesktop.status())
      assert(status.ok && status.data.logAvailable)
      assert.equal(status.data.version, version)
      assert(fs.statSync(path.join(profile, 'workspace', 'workspace.json')).isFile())
      assert(fs.statSync(path.join(profile, 'logs', 'desktop.log')).isFile())
      pid = runtimePID(proc.pid)
      verified = true
      const origin = new URL(page.url()).origin
      assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/)
      for (const route of ['/', '/api/health', '/api/state']) {
        const response = await fetch(origin + route, {
          signal: AbortSignal.timeout(3000),
          redirect: 'manual',
        })
        assert.equal(response.status, 403, 'Unauthenticated access to ' + route)
      }
      assert.equal((await read(page, 'health')).version, version)
      await button(page, '注册账号').waitFor()
    }
    await verifyWindow()
    const result = await scenario(page, async () => {
      const previous = pid
      interruptOwnedRuntime(profile, proc.pid, previous)
      await page.getByRole('alert').filter({ hasText: '本地服务意外退出' }).waitFor()
      assert.equal((await page.evaluate(() => window.quoteFlowDesktop.status())).data.runtime, 'offline')
      await checkReply(page)
      await shot(page, 'desktop-offline')
      await button(page, '重新连接').click()
      await button(page, '注册账号').waitFor()
      await verifyWindow()
      assert.notEqual(pid, previous)
      assert.equal((await read(page, 'auth')).user, null)
    })
    assert.deepEqual(errors, [])
    await page.evaluate(() => {
      setTimeout(() => window.close(), 0)
    })
    await waitFor('Electron process did not exit', ended, 10000)
    assert.equal(proc.exitCode, 0)
    await waitFor('Go process still running', () => gone(pid), 5000)
    return result
  } finally {
    if (!ended() && proc.pid) {
      if (verified && !page.isClosed()) await page.close().catch(() => {})
      if (!ended()) await delay(1000)
      if (!ended()) proc.kill()
      await waitFor('Test process cleanup failed', ended, 5000)
    }
    if (browser?.isConnected()) await browser.close()
    if (pid) await waitFor('Runtime cleanup failed', () => gone(pid), 5000)
  }
}

async function main() {
  assert(
    process.platform === 'win32' && exe && path.isAbsolute(exe) && fs.statSync(exe).isFile(),
    'Set QF_DESKTOP_EXE to the absolute path of unpacked QuoteFlow.exe on Windows',
  )
  if (shots) fs.mkdirSync(shots, { recursive: true })
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'qf-desktop-'))
  try {
    const { traceId, teamId } = await exercise(profile, registerAndAnalyze)
    const sentinel = randomUUID()
    console.log('PASS  Desktop guard, registration, catalog, customer reply and process shutdown')
    // Synthetic loopback settings only. No synchronization or external messages.
    await exercise(
      profile,
      async (page, reconnect) => {
        await verifyRecovery(page, traceId, reconnect)
        await field(page, '用户名').fill(username)
        await field(page, '密码').fill(password)
        await button(page, '登录').click()
        await page.locator('.entrypoint').waitFor()
        await verifyChannelScope(page, teamId, sentinel)
      },
      {
        QUOTEFLOW_CHANNEL_TEAM: teamId,
        QUOTEFLOW_MAIL_ADDRESS: 'qa@example.com',
        QUOTEFLOW_MAIL_USERNAME: 'qa@example.com',
        QUOTEFLOW_MAIL_PASSWORD: sentinel,
        QUOTEFLOW_MAIL_IMAP: '127.0.0.1:993',
        QUOTEFLOW_MAIL_SMTP: '127.0.0.1:465',
      },
    )
    const log = fs.readFileSync(path.join(profile, 'logs', 'desktop.log'), 'utf8')
    assert.equal(log.match(/desktop event=ready\b/g)?.length, 3)
    assert.equal(log.match(/desktop event=unexpected_exit\b/g)?.length, 1)
    assert.equal(log.match(/desktop event=stopped\b/g)?.length, 2)
    assert(log.includes('trace_id=' + traceId + ' op=analyze status=success'))
    assert.match(log, /op=conversation status=success code= http=0 .*model_calls=0 .*stored=true/)
    assert(
      !log.includes(password) &&
        !log.includes(inquiry) &&
        !log.includes(sentinel) &&
        !log.includes('qa@example.com'),
    )
    assert(!/model_calls=[1-9]|[a-f0-9]{64}|event=unavailable/.test(log))
    console.log(
      'PASS  Restart, runtime interruption, reconnect, login, restore, save, trace and sanitized log. No model calls.',
    )
  } finally {
    await fs.promises.rm(checkedProfile(profile), {
      recursive: true,
      force: true,
      maxRetries: 12,
      retryDelay: 200,
    })
  }
}

main().catch((error) => {
  console.error(String(error.stack ?? error).replaceAll(password, '[redacted]'))
  process.exitCode = 1
})
