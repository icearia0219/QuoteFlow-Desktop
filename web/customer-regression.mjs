// Start the compiled application on a disposable data file. No user account or API key is used.
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdtemp, rm } from 'node:fs/promises'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import assert from 'node:assert/strict'

const root = fileURLToPath(new URL('../', import.meta.url))
const dir = await mkdtemp(join(tmpdir(), 'qf-replies-'))
const probe = createServer().listen(0, '127.0.0.1')
await once(probe, 'listening')
const port = probe.address().port
await new Promise((resolve) => probe.close(resolve))
const api = 'http://127.0.0.1:' + port + '/api/'
const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !/^QUOTEFLOW_/i.test(key)))
env.QUOTEFLOW_DATA = join(dir, 'fixture.json')
env.QUOTEFLOW_PORT = String(port)
const child = spawn(resolve(root, process.env.QF_SMOKE_BINARY || 'QuoteFlow.exe'), [], {
  cwd: process.env.QF_SMOKE_ROOT || root,
  env,
  windowsHide: true,
  stdio: 'ignore',
})
try {
  for (let i = 0; i < 60; i++) {
    if ((await fetch(api + 'health').catch(() => null))?.ok) break
    await delay(100)
  }
  const headers = { 'Content-Type': 'application/json' }
  const auth = await fetch(api + 'auth/demo', { method: 'POST', headers, body: '{}' })
  if (auth.ok) {
    headers.cookie = auth.headers.get('set-cookie').split(';')[0]
    headers['X-QuoteFlow-User'] = (await auth.json()).user.id
  } else if (!process.env.QF_BASELINE) throw Error('Demo session failed')
  const state = await (await fetch(api + 'state', { headers })).json()
  assert(!state.model)
  const original = state.quotes.find((q) => q.id === 'QT-1026')
  const ask = async (message, current, sourceTraceId) => {
    const resp = await fetch(api + 'analyze', {
      method: 'POST',
      headers,
      body: JSON.stringify({ customerId: 'c01', message, current, sourceTraceId }),
    })
    const r = await resp.json()
    assert(resp.ok, r.error)
    assert.equal(r.engine, 'local')
    return r
  }
  const cases = [
    ['要一百个小号礼品盒白色的多少钱', 52000, ['100', '小号', '白色', '5.20', '520']],
    ['白色小号礼品盒100个，大号的白色礼品盒200个', 196000, ['100', '200', '5.20', '7.20', '1960']],
    ['500个纸袋多少钱', 100000, ['500', '2.00', '1000']],
    ['200个白色礼品盒多少钱', 0, ['大号', '小号', '？']],
    ['200个白色礼品盒多少钱 → 小号的', 90000, ['200', '小号', '4.50', '900']],
    ['想要小号白色礼盒', 0, ['多少', '？']],
    ['要100个红色小号礼品盒', 0, []],
    ['如果纸袋改成300个多少钱？', 216000, ['300', '2.40', '2160'], true],
    [
      '纸袋改成3700个吧，盒子先不要了，价格还是按昨天的算吧。另外这周不用催我，下周三我联系你。',
      740000,
      ['3700', '盒子', '核对', '下周三等您联系'],
      true,
    ],
    ['要7000个牛皮纸袋', 1400000, []],
    ['100个小号白色礼品盒，印logo，含运费吗', 52000, []],
    ['这周不用催我，下周三我联系你。', 244000, ['等您联系'], true],
    ['这周不用再催我了', 244000, ['不打扰'], true],
    ['这周不用催我，我下周三再联系你', 244000, ['下周三等您联系'], true],
    ['这周不用催我，下周三再联系我', 244000, ['下周三再和您联系'], true],
    ['纸袋500个，每个一元八角五分', 92500, ['1.85']],
    ['牛皮袋500个，单价1块8毛5分', 92500, ['1.85']],
    ['大号礼盒200个，小号礼盒300个，纸袋500个 → 盒子这次先不要了 → 都别取消了', 379000, []],
    ['大号礼盒200个，小号礼盒300个，纸袋500个 → 盒子这次先不要了 → 保留大号，小号不要了', 244000, []],
    ['纸袋改成3700个，盒子不要了，价格按昨天算 → 改成3800个，单价不变', 760000, ['核对'], true],
  ]
  cases.push(
    ['纸袋500个 → 那就来三百个吧', 72000, ['300', '720']],
    ['纸袋500个 → 纸袋改成600个，其他照旧', 120000, ['600', '1200']],
    ['500个纸袋取消跟进提醒', 100000, []],
    ['牛皮纸袋500个，小号白盒300个 → 那就来三百个吧', 235000, ['哪款']]
  )
  let ok = 0
  for (const [msg, total, need, update] of cases) {
    let current = update ? original : undefined,
      r
    for (const m of msg.split(' → ')) {
      r = await ask(m, current, r?.traceId)
      current = r.draft
    }
    const reply = r.reply.replaceAll(',', '')
    let pass =
      current.total === total &&
      need.every((v) => reply.includes(v)) &&
      !/已整理|[a-z]{2}-\d|整行|审批|阶梯价|审核|系统|人工|提交/i.test(reply)
    if (msg.includes('红色')) pass = pass && current.questions.length > 0 && !/520|5.20/.test(reply)
    if (msg.includes('7000'))
      pass = pass && /核实|核对|确认|备货|现货|库存/.test(reply) && current.warnings.length > 0
    if (msg.includes('logo')) pass = pass && /运费|配送费/.test(reply) && /印|定制/.test(reply)
    if (msg.includes('3700'))
      pass = pass && !/7400|成交价|2.00/.test(reply) && r.priceLookups?.[0]?.status === 'missing'
    if (msg.includes('3800')) pass = pass && !/7600/.test(reply) && current.questions.length > 0
    if (msg.includes('等您联系') || msg.includes('联系你'))
      pass = pass && current.awaitCustomer === true && !!current.followUp
    if (msg.endsWith('再催我了')) pass = pass && current.awaitCustomer === true && !current.followUp
    if (msg.endsWith('再联系我')) pass = pass && !current.awaitCustomer && !!current.followUp
    if (msg.endsWith('都别取消了'))
      pass =
        pass && current.items.length === 3 && !current.questions.length && !/取消|删除|先不做/.test(reply)
    if (msg.endsWith('小号不要了'))
      pass =
        pass &&
        current.items.length === 2 &&
        !current.questions.length &&
        current.items.some((i) => i.sku === 'BX-01')
    if (msg.endsWith('取消跟进提醒'))
      pass = pass && current.awaitCustomer === true && !current.followUp && current.items.length === 1
    if (msg.includes('小号白盒300个'))
      pass = pass && current.questions.length > 0 && current.items.length === 2
    if (pass) ok++
    console.log((pass ? 'PASS ' : 'FAIL ') + msg + ' | ' + current.total / 100 + ' | ' + r.reply)
  }
  console.log(ok + '/' + cases.length)
  if (!process.env.QF_BASELINE) assert.equal(ok, cases.length)
} finally {
  if (child.pid && child.exitCode === null) {
    const done = once(child, 'exit')
    child.kill()
    await done
  }
  await rm(dir, { recursive: true, force: true, maxRetries: 3 })
}
