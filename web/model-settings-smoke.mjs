import assert from 'node:assert/strict'
import { withWorkspace } from './flow-fixture.mjs'

// Read the server-provided registry. Never forward a probe or a credential:
// even the successful and failed switch responses below are browser fixtures.
await withWorkspace(async ({ page, origin, button, open, shot, narrow }) => {
  const api = origin + '/api/deepseek'
  const key = 'fake-quoteflow-model-secret'
  const providers = (await (await page.request.get(api)).json()).providers
  assert(providers?.length)
  const attempts = []
  let selection, last, lastSelection
  await page.route('**/api/deepseek', async (route) => {
    const req = route.request()
    if (req.method() === 'POST') {
      const posted = req.postDataJSON()
      attempts.push(posted)
      if (posted.disconnect) selection = last = lastSelection = undefined
      else {
        const { enable, key: _key, ...config } = posted
        const passed = config.provider !== 'compatible'
        lastSelection = config
        last = {
          passed,
          message: passed ? '商品与金额验证通过。' : '工具提案金额不匹配。',
          requests: 2,
          durationMs: 90,
          status: 200,
          tools: ['search_products', 'propose'],
          code: passed ? '' : 'amount',
        }
        if (passed && enable) selection = config
      }
    }
    await route.fulfill({
      json: { active: !!selection, selection, checking: false, last, lastSelection, providers },
    })
  })
  const panel = page.getByRole('region', { name: '模型连接' })
  const field = (name) => panel.getByLabel(name, { exact: true })
  const service = field('服务商'),
    model = field('模型'),
    level = field('推理强度'),
    manual = field('模型 ID'),
    url = field('接口基础地址')
  const password = panel.locator('input[type=password]')
  const consent = panel.getByRole('checkbox')
  const current = panel.locator('.qfm-live b')
  const outcome = panel.getByRole('status')
  const levels = () => level.locator('option').evaluateAll((nodes) => nodes.map((n) => n.value))
  await open('settings', '工作区设置')
  await service.waitFor()
  assert.equal(await service.inputValue(), 'deepseek')
  assert.equal(await level.inputValue(), 'default')
  assert.equal(await url.count(), 0)
  assert.equal(await consent.isChecked(), false)
  for (const p of providers) {
    await service.selectOption(p.id)
    for (const m of p.models || []) {
      await model.selectOption(m.id)
      assert.deepEqual(await levels(), m.efforts)
      assert.equal(await level.isDisabled(), m.efforts.length === 1)
    }
    if (p.models?.length) {
      await model.selectOption('')
      await manual.fill('custom/unlisted-1')
      assert.deepEqual(await levels(), ['default'])
      assert(await level.isDisabled())
      await button('从列表选择').click()
      assert.equal(await model.inputValue(), p.models[0].id)
    }
  }
  await service.selectOption('deepseek')
  await model.selectOption('deepseek-v4-pro')
  await level.selectOption('max')
  await password.fill(key)
  await button('仅测试一次').click()
  await outcome.getByText('商品与金额验证通过。').waitFor()
  assert.deepEqual(attempts, [
    { provider: 'deepseek', model: 'deepseek-v4-pro', effort: 'max', key, enable: false },
  ])
  assert.equal(await password.inputValue(), '')
  assert.equal(await current.count(), 0)
  await password.fill(key)
  await consent.check()
  await service.selectOption('openai')
  assert.equal(await password.inputValue(), '')
  assert(!(await consent.isChecked()))
  assert.equal(await outcome.count(), 0)
  await model.selectOption('gpt-5.4')
  await level.selectOption('xhigh')
  await model.selectOption('gpt-4.1-mini')
  assert(await level.isDisabled())
  assert.equal(await level.inputValue(), 'default')
  await model.selectOption('gpt-5.4')
  await level.selectOption('high')
  await page.evaluate(() => window.scrollTo(0, 0))
  await shot('model-settings')
  await password.fill(key)
  await consent.check()
  await button('测试并连接').click()
  await current.waitFor()
  assert.match(await current.innerText(), /OpenAI.*gpt-5\.4.*高/)
  assert.deepEqual(attempts.at(-1), {
    provider: 'openai',
    model: 'gpt-5.4',
    effort: 'high',
    key,
    enable: true,
  })
  await button('更换模型').click()
  await service.selectOption('compatible')
  await manual.fill('workspace/private-model:v2')
  await level.selectOption('medium')
  await url.fill('https://one.example/v1')
  await password.fill(key)
  await consent.check()
  await url.fill('https://two.example/v1')
  assert.equal(await password.inputValue(), '')
  assert(!(await consent.isChecked()))
  for (const invalid of [
    'http://example.com',
    'https://example.com/v1/chat/completions/',
    'https://example.com/v1?token=fake',
    'https://user@example.com',
    'https://localhost/v1',
    'https://192.168.1.10/v1',
    'https://example.com:8080/v1',
    'https://example.com/v1/../v2',
  ]) {
    await url.fill(invalid)
    await password.fill(key)
    await button('仅测试一次').click()
    await panel.getByRole('alert').filter({ hasText: /HTTPS/ }).waitFor()
    assert.equal(attempts.length, 2)
  }
  await url.fill('https://two.example:443/v1/')
  await password.fill(key)
  await consent.check()
  await button('测试并连接').click()
  await outcome.getByText('工具提案金额不匹配。').waitFor()
  assert.deepEqual(attempts.at(-1), {
    provider: 'compatible',
    model: 'workspace/private-model:v2',
    effort: 'medium',
    key,
    enable: true,
    baseUrl: 'https://two.example:443/v1',
  })
  assert.equal(await password.inputValue(), '')
  assert.match(await current.innerText(), /OpenAI.*gpt-5\.4.*高/)
  assert.match(await outcome.innerText(), /测试未通过.*private-model/)
  assert.match(await outcome.innerText(), /仍在使用 OpenAI.*gpt-5\.4/)
  assert(
    !(await page.evaluate(
      (secret) =>
        JSON.stringify([localStorage, sessionStorage]).includes(secret) ||
        document.body.innerText.includes(secret),
      key
    ))
  )
  await narrow()
  await panel.scrollIntoViewIfNeeded()
  await shot('model-settings-rejected')
  await page.reload()
  await current.waitFor()
  assert.match(await current.innerText(), /OpenAI.*gpt-5\.4.*高/)
  assert.match(await outcome.innerText(), /测试未通过.*private-model/)
  await button('断开连接').click()
  await service.waitFor()
  assert.deepEqual(attempts.at(-1), { disconnect: true })
  assert.equal(await password.inputValue(), '')
  assert.equal(await current.count(), 0)
  assert.equal(attempts.length, 4)
})
console.log(
  'PASS  Provider registry, custom IDs, per-model reasoning, private key reset and failed model switch (simulated POST)'
)
