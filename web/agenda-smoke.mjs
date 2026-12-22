import assert from 'node:assert/strict'
import { withWorkspace } from './flow-fixture.mjs'

await withWorkspace(async ({ page, open, button, state, dialog, narrow, shot }) => {
  await page.locator('.qf-today-title').waitFor()
  await page.locator('.qf-today-title').click()
  await page.getByRole('heading', { name: '今日待办' }).waitFor()
  const tasks = page.locator('.qf-agenda-row')
  const a = (await state()).agenda
  assert(a.some((t) => t.kind === 'follow') && a.some((t) => t.kind === 'review'))
  assert.deepEqual(
    a.map((x) => x.priority),
    a.map((x) => x.priority).sort((x, y) => x - y)
  )
  assert.equal(await tasks.count(), a.length)
  await narrow()
  await open('inbox', '消息中心')
  await button('录入消息').click()
  await dialog.getByLabel('归属客户').selectOption('c01')
  await dialog.getByLabel('消息正文').fill('测试客户原文禁止进入待办')
  await button('确认录入').click()
  await page.locator('.inbox-body').waitFor()
  const m = (await state()).messages[0]
  await page.getByRole('link', { name: '查看提醒' }).click()
  const task = page.locator('.qf-agenda-row[href="#inbox/' + m.id + '"]')
  await task.waitFor()
  assert(!(await task.innerText()).includes(m.text))
  await shot('agenda')
  await page.getByRole('link', { name: /待回复 1/ }).click()
  await task.waitFor()
  assert.equal(await tasks.count(), 1)
  await page.getByRole('searchbox', { name: '搜索待办' }).fill('未找到')
  await button('清除筛选').click()
  await task.click()
  await button('归档').click()
  await button('恢复消息').waitFor()
  await page.getByRole('link', { name: '查看提醒' }).click()
  await page.getByRole('heading', { name: '今日待办' }).waitFor()
  assert.equal(await task.count(), 0)
  console.log('PASS  Today agenda, counts, private message, search, routing and archive refresh')
})
