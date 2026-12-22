import assert from 'node:assert/strict'
import { withWorkspace } from './flow-fixture.mjs'
await withWorkspace(async ({ page, origin, button, shot, state, narrow }) => {
  await page.goto(origin)

  const input = page.getByLabel('客户询价', { exact: true })
  await input.waitFor()
  const choice = page.getByLabel('对话模型', { exact: true })
  const effort = page.getByLabel('对话推理强度', { exact: true })
  const text = '牛皮纸袋500个'
  await input.fill(text)
  await choice.selectOption('settings')
  await page.getByRole('dialog').getByLabel('服务商', { exact: true }).waitFor()
  await page.getByRole('dialog').getByRole('button', { name: '关闭' }).click()
  assert.equal(await input.inputValue(), text)
  const before = await state()
  const providers = (await (await page.request.get(origin + '/api/deepseek')).json()).providers
  const selection = { provider: 'openai', model: 'gpt-5.4', effort: 'default' }
  const modelOptions = providers.find((p) => p.id === 'openai')
  const sent = []
  await page.route(origin + '/api/state', async (r) =>
    r.fulfill({ json: { ...before, model: selection.model, selection, modelOptions } })
  )
  await page.route(origin + '/api/deepseek', async (r) => {
    assert.equal(r.request().method(), 'GET')
    await r.fulfill({ json: { active: true, selection, providers } })
  })
  await page.route(origin + '/api/analyze', async (r) => {
    const payload = r.request().postDataJSON()
    sent.push(payload)
    await r.fulfill({ response: await r.fetch({ postData: { ...payload, route: { mode: 'local' } } }) })
  })
  await page.reload()
  await input.fill(text)
  await choice.selectOption('id:gpt-4.1-mini')
  assert(await effort.isDisabled())
  await choice.selectOption('id:gpt-5.4-mini')
  await effort.selectOption('high')
  assert.equal(sent.length, 0)
  assert.equal(await input.inputValue(), text)
  await shot('picker-home')
  await button('解析询价').click()
  await page.getByText('回复建议', { exact: true }).first().waitFor()
  assert.equal(sent.length, 1)
  assert.deepEqual(sent[0].route, {
    mode: 'direct',
    base: selection,
    target: { ...selection, model: 'gpt-5.4-mini', effort: 'high' },
  })
  assert.equal(await choice.inputValue(), 'id:gpt-5.4-mini')
  assert.equal(await effort.inputValue(), 'high')
  await shot('picker-editor')
  await choice.selectOption('auto')
  await effort.selectOption('low')
  await choice.selectOption('local')
  assert.equal(await effort.count(), 0)
  assert.equal(sent.length, 1)
  await narrow()
  await page.setViewportSize({ width: 1360, height: 900 })
  const report = await (
    await page.request.post(origin + '/api/compare', {
      headers: { Origin: origin, 'X-QuoteFlow-User': before.user.id },
      data: { live: false, limit: 8 },
    })
  ).json()
  assert.equal(report.mode, 'scripted')
  let samples = 0
  await page.route(origin + '/api/compare', async (r) => {
    const data = r.request().postDataJSON()
    assert(data.confirmed && data.live && data.route.target.model === 'gpt-5.4-mini')
    samples++
    await r.fulfill({
      headers: { 'X-Trace-ID': String(samples).repeat(32) },
      json: {
        ...report,
        mode: 'live',
        assisted: {
          ...report.assisted,
          modelCalls: 2,
          promptTokens: 2000,
          completionTokens: 1000,
          usageReports: samples === 1 ? 2 : 1,
        },
      },
    })
  })
  await page.goto(origin + '/#eval')
  for (const level of ['high', 'low']) {
    await button('真实模型对照').click()
    await page.getByLabel('评测模型').selectOption('gpt-5.4-mini')
    await page.getByLabel('评测推理强度').selectOption(level)
    await page.getByLabel('输入单价', { exact: false }).fill('2')
    await page.getByLabel('输出单价', { exact: false }).fill('4')
    await button('确认运行真实对照').click()
    await page.getByText('gpt-5.4-mini · ' + (level === 'high' ? '高' : '低'), { exact: true }).waitFor()
  }
  assert.equal(samples, 2)
  const rows = page.locator('.live-history tbody tr')
  assert.equal(await rows.count(), 2)
  assert.equal(await rows.first().locator('td').last().innerText(), '—')
  assert.equal(await rows.last().locator('td').last().innerText(), '¥0.008000')
})
console.log('PASS · composer model, effort, offline choice, handoff, no provider call or draft change')
