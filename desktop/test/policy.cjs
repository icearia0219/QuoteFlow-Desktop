const assert = require('node:assert/strict')
const test = require('node:test')
const { readyOrigin, inRuntime, isPage, cleanChildEnv, runtimeEvent } = require('../out/policy')
const port = 30123
const version = require('../package.json').version
test('only accept the exact version and an ephemeral loopback endpoint', () => {
  const origin = readyOrigin(JSON.stringify({ version, port }), version)
  assert.equal(origin, 'http://127.0.0.1:30123')
  for (const input of [
    null,
    {},
    { port, version: 'other' },
    ...[0, 65536, 0.5, '1'].map((port) => ({ version, port })),
  ])
    assert.throws(() => readyOrigin(JSON.stringify(input), version))
  assert(isPage(origin + '/#logs', origin))
  assert(inRuntime(origin + '/api/auth', origin))
  for (const u of [
    origin + '/api/auth',
    origin + '?debug',
    'https://127.0.0.1:30123',
    'http://user@127.0.0.1:30123',
    'http://127.0.0.1:30124',
    'file:///app',
    'about:blank',
    'blob:' + origin + '/id',
  ])
    assert(!isPage(u, origin))
})
test('do not pass server defaults or model secrets into the standalone workspace', () => {
  const env = cleanChildEnv(
    {
      QUOTEFLOW_API_KEY: 'secret',
      GITHUB_TOKEN: 'not-used',
      QUOTEFLOW_DATABASE_URL: 'secret',
      QUOTEFLOW_PORT: '8787',
      SystemRoot: 'example',
    },
    'capability',
    'test'
  )
  assert.deepEqual(env, {
    SystemRoot: 'example',
    QUOTEFLOW_DESKTOP: '1',
    QUOTEFLOW_DATA: 'test',
    QUOTEFLOW_DESKTOP_TOKEN: 'capability',
  })
})
test('drop arbitrary child output, keep technical trace and completion', () => {
  const start = 'trace_id=' + '0'.repeat(32) + ' op=order status=started'
  assert.equal(runtimeEvent(start), start)
  assert.equal(runtimeEvent(start + ' secret'), undefined)
  assert.equal(runtimeEvent('customer text'), undefined)
  const finish =
    'trace_id=' +
    'a'.repeat(32) +
    ' op=quote status=success code= http=200 duration_ms=4.25 model_calls=0 tool_calls=0 stored=true'
  assert.equal(runtimeEvent('2026/12/14 01:02:03 ' + finish), finish)
})
