import { useEffect, useRef, useState } from 'react'
import { api, RunLink } from './shared'
import './model-settings.css'

export type Selection = { provider: string; model: string; effort: string; baseUrl?: string }
export type Provider = {
  id: string
  name: string
  models: { id: string; efforts: string[] }[]
  custom: boolean
  customEfforts?: string[]
  baseUrl?: string
}
export type Session = {
  active: boolean
  checking: boolean
  providers?: Provider[]
  selection?: Selection
  lastSelection?: Selection
  last?: {
    passed: boolean
    message: string
    requests: number
    tools: string[]
    durationMs: number
    status: number
    code?: string
    retry?: string
  }
}

const legacy: Provider = {
  id: 'deepseek',
  name: 'DeepSeek',
  models: [{ id: 'deepseek-flash', efforts: ['default'] }],
  custom: false,
}
export const efforts: Record<string, string> = {
  default: '跟随模型默认',
  disabled: '关闭思考',
  none: '不启用推理',
  minimal: '最低',
  low: '低',
  medium: '中',
  high: '高',
  xhigh: '极高',
  max: '最高',
}
const modelID = /^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,127}$/

export function allowedEfforts(provider: Provider, id: string) {
  const values = provider.models?.find((m) => m.id === id.trim())?.efforts
  return values?.length ? values : provider.customEfforts?.length ? provider.customEfforts : ['default']
}
export function describe(options: Provider[], s: Selection) {
  const service = options.find((p) => p.id === s.provider)?.name || s.provider
  return [service, s.model, efforts[s.effort] || s.effort, s.provider === 'compatible' ? s.baseUrl : '']
    .filter(Boolean)
    .join(' · ')
}
// Early feedback only. The server validates DNS and the actual peer on each connection.
function validBase(s: string) {
  try {
    const host = new URL(s).hostname
    const match = /^https:\/\/([^/]+)((?:\/[a-z0-9._~-]+)*\/?)$/i.exec(s)
    if (
      !match ||
      s.length > 2048 ||
      (match[1].toLowerCase() !== host && match[1].toLowerCase() !== host + ':443')
    )
      return false
    if (/\/(?:\.{1,2}|chat\/completions)(?:\/|$)/i.test(match[2])) return false
    if (host.startsWith('[')) return /^\[[23][a-f0-9]{3}:/i.test(host)
    if (!host.includes('.') || /\.(localhost|local|localdomain|lan|internal|home\.arpa)$/i.test(host))
      return false
    return !/^(0|10|127|169\.254|172\.(?:1[6-9]|2\d|3[01])|192\.168)\./.test(host)
  } catch {
    return false
  }
}

export default function ModelSettings({ reload }: { reload: () => Promise<void> }) {
  const input = useRef<HTMLInputElement>(null)
  const [session, setSession] = useState<Session>()
  const [request, setRequest] = useState(0)
  const [traceId, setTraceId] = useState('')
  const [busy, setBusy] = useState<'probe' | 'disconnect'>()
  const [error, fail] = useState('')
  const [enable, setEnable] = useState(false)
  const [editing, edit] = useState(false)
  const [manual, typeModel] = useState(false)
  const [draft, select] = useState<Selection>({ provider: '', model: '', effort: 'default' })
  const [showLast, displayReport] = useState(true)
  const providers = session?.providers ?? [legacy]
  const provider = providers.find((p) => p.id === draft.provider) || providers[0]
  const compatible = provider?.id === 'compatible'
  const models = provider?.models || []
  const custom = manual || !models.length
  const levels = provider ? allowedEfforts(provider, draft.model) : []
  const locked = !!busy || !!session?.checking
  const live =
    session?.active &&
    (session.selection ||
      (!session.providers
        ? { provider: legacy.id, model: legacy.models[0].id, effort: 'default' }
        : undefined))
  const report = showLast && !locked && session?.last

  function resetKey() {
    if (input.current) input.current.value = ''
    setEnable(false)
  }
  function clearReport() {
    displayReport(false)
    setTraceId('')
    fail('')
  }
  function configure(p: Provider, choice?: Selection) {
    resetKey()
    const model = choice?.model || p.models?.[0]?.id || ''
    const allowed = allowedEfforts(p, model)
    const effort = choice?.effort || 'default'
    select({
      provider: p.id,
      model,
      effort: allowed.includes(effort) ? effort : allowed[0],
      baseUrl: p.id === 'compatible' ? choice?.baseUrl || '' : undefined,
    })
    typeModel(!p.models?.some((x) => x.id === model))
  }

  useEffect(() => {
    const ctrl = new AbortController()
    let timer = 0
    async function read() {
      try {
        const s = await api<Session>('deepseek', undefined, undefined, ctrl.signal)
        if (ctrl.signal.aborted) return
        setSession(s)
        const options = s.providers ?? [legacy]
        const selected = s.active ? s.selection : s.lastSelection
        const p = options.find((x) => x.id === selected?.provider) || options[0]
        if (p) configure(p, selected?.provider === p.id ? selected : undefined)
        if (s.checking) timer = window.setTimeout(read, 1500)
      } catch {
        if (!ctrl.signal.aborted) fail('无法读取当前模型连接。请检查本地服务后重试。')
      }
    }
    void read()
    return () => {
      ctrl.abort()
      window.clearTimeout(timer)
    }
  }, [request])

  function changeModel(model: string, free: boolean) {
    clearReport()
    typeModel(free)
    const allowed = allowedEfforts(provider, model)
    select({ ...draft, model, effort: allowed.includes('default') ? 'default' : allowed[0] })
  }

  async function test(disconnect = false) {
    if (!session || locked) return
    clearReport()
    const key = input.current?.value.trim()
    const selected: Selection = { provider: provider?.id, model: draft.model.trim(), effort: draft.effort }
    if (!disconnect) {
      if (compatible) {
        const url = (draft.baseUrl || '').trim()
        if (!validBase(url))
          return fail('请填写公网 HTTPS 基础地址，仅支持 443 端口。请去掉账号、参数和 /chat/completions。')
        selected.baseUrl = url.replace(/\/+$/, '')
      }
      if (!modelID.test(selected.model) || selected.model.includes('://') || /^sk-/i.test(selected.model))
        return fail('请填写服务商提供的模型 ID，使用英文或数字开头，最多 128 个字符。')
      if (!levels.includes(selected.effort)) return fail('请重新选择推理强度。')
      if (!key) return fail('请输入 ' + provider.name + ' API Key。')
      if (selected.model.includes(key) || selected.baseUrl?.includes(key)) {
        resetKey()
        return fail('密钥只能填入 API Key 栏。请检查模型 ID 和接口地址。')
      }
    }
    const payload = disconnect
      ? { disconnect: true }
      : session.providers
        ? { key, enable, ...selected }
        : { key, enable }
    setBusy(disconnect ? 'disconnect' : 'probe')
    resetKey()
    try {
      const next = await api<Session>('deepseek', payload, disconnect ? undefined : setTraceId)
      setSession({
        ...next,
        providers: next.providers ?? session.providers,
        lastSelection: next.lastSelection || (!disconnect ? selected : undefined),
      })
      if (disconnect || (next.active && enable && next.last?.passed)) edit(false)
      displayReport(!disconnect)
      await reload()
    } catch (e) {
      fail((e as Error).message)
    } finally {
      setBusy(undefined)
    }
  }

  return (
    <section className="panel pad settings qfm" aria-label="模型连接">
      <header>
        <h2>模型连接</h2>
        <span>
          {!session
            ? error
              ? '状态未知'
              : '正在读取…'
            : locked
              ? busy === 'disconnect'
                ? '正在断开…'
                : '正在测试…'
              : session.active
                ? '当前登录已连接'
                : '当前登录未连接'}
        </span>
      </header>

      {session?.active && (
        <div className="qfm-live">
          <b>{live ? describe(providers, live) : '已启用模型'}</b>
          <button
            className="link"
            disabled={locked}
            onClick={() => {
              clearReport()
              const current = providers.find((p) => p.id === session.selection?.provider) || provider
              if (current) configure(current, session.selection)
              edit(!editing)
            }}
          >
            {editing ? '取消更换' : '更换模型'}
          </button>
          <button className="btn" disabled={locked} onClick={() => void test(true)}>
            断开连接
          </button>
        </div>
      )}

      {session && !provider && <p>当前服务未提供可用模型，请检查服务配置。</p>}
      {session && provider && (!session.active || editing) && (
        <form
          onSubmit={(e) => {
            e.preventDefault()
            void test()
          }}
          autoComplete="off"
        >
          <p>用虚构询价验证商品查询、工具调用和报价金额。测试可能产生费用，不会提交工作区数据。</p>
          <div className="qfm-grid">
            <label>
              服务商
              <select
                aria-label="服务商"
                className="field"
                value={provider.id}
                disabled={locked || providers.length === 1}
                onChange={(e) => {
                  clearReport()
                  configure(providers.find((p) => p.id === e.target.value)!)
                }}
              >
                {providers.map((p) => (
                  <option value={p.id} key={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </label>
            <div>
              <div className="qfm-caption">
                <label htmlFor="qfm-model">{custom ? '模型 ID' : '模型'}</label>
                {custom && models.length > 0 && (
                  <button
                    type="button"
                    className="link"
                    disabled={locked}
                    onClick={() => changeModel(models[0].id, false)}
                  >
                    从列表选择
                  </button>
                )}
              </div>
              {custom ? (
                <input
                  className="field"
                  id="qfm-model"
                  autoComplete="off"
                  disabled={locked}
                  placeholder="输入模型 ID"
                  value={draft.model}
                  spellCheck={false}
                  onChange={(e) => changeModel(e.target.value, true)}
                />
              ) : (
                <select
                  className="field"
                  id="qfm-model"
                  value={draft.model}
                  disabled={locked || (!provider.custom && models.length === 1)}
                  onChange={(e) => changeModel(e.target.value, !e.target.value)}
                >
                  {models.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.id}
                    </option>
                  ))}
                  {provider.custom && <option value="">手动输入模型 ID…</option>}
                </select>
              )}
            </div>
            <label>
              推理强度
              <select
                aria-label="推理强度"
                className="field"
                value={draft.effort}
                disabled={locked || levels.length === 1}
                onChange={(e) => {
                  clearReport()
                  select({ ...draft, effort: e.target.value })
                }}
              >
                {levels.map((code) => (
                  <option key={code} value={code}>
                    {efforts[code] || code}
                  </option>
                ))}
              </select>
            </label>
          </div>
          {compatible && (
            <div className="qfm-base">
              <label>
                接口基础地址
                <input
                  className="field"
                  disabled={locked}
                  value={draft.baseUrl ?? ''}
                  placeholder="https://api.example.com/v1"
                  autoComplete="off"
                  spellCheck={false}
                  onChange={(e) => {
                    clearReport()
                    resetKey()
                    select({ ...draft, baseUrl: e.target.value })
                  }}
                />
              </label>
              <p>
                请使用可信的公网 HTTPS 地址（端口 443），省略 /chat/completions。该服务会收到密钥和请求内容。
              </p>
            </div>
          )}
          <label className="qfm-key">
            API Key
            {!compatible && provider.baseUrl && <span>{provider.baseUrl}</span>}
            <input
              ref={input}
              className="field"
              aria-label={provider.name + ' API Key'}
              type="password"
              autoComplete="off"
              spellCheck={false}
              placeholder="输入当前服务商的密钥"
              disabled={locked}
              onChange={clearReport}
            />
          </label>
          <div className="qfm-go">
            <label>
              <input
                checked={enable}
                type="checkbox"
                disabled={locked}
                onChange={(e) => {
                  clearReport()
                  setEnable(e.target.checked)
                }}
              />
              测试通过后，在当前登录会话中启用模型
            </label>
            <button type="submit" className="btn primary" disabled={locked}>
              {locked ? '正在测试…' : enable ? '测试并连接' : '仅测试一次'}
            </button>
          </div>
          <p className="qfm-privacy">
            {enable
              ? '启用后，智能询价会向' +
                provider.name +
                '发送询价内容、相关商品及该客户的部分报价历史。密钥仅在会话内存中保留，断开、退出、会话到期或服务重启时清除。'
              : session.active
                ? '只有新模型测试通过且选择启用后，才会替换当前连接。'
                : '仅测试一次不会保存密钥，也不会改变当前的询价模式。'}
          </p>
        </form>
      )}
      {error && (
        <div role="alert" className="qfm-error">
          {error}
          {(!session || session.checking) && (
            <button
              className="link"
              onClick={() => {
                fail('')
                setRequest((n) => n + 1)
              }}
            >
              重新读取
            </button>
          )}
        </div>
      )}
      {report && (
        <div role="status" className="qfm-result">
          <div>
            {report.passed ? '测试通过' : '测试未通过'}
            {session.lastSelection && ' · ' + describe(providers, session.lastSelection)}
          </div>
          <b>{report.message}</b>
          {!report.passed && live && <div>仍在使用 {describe(providers, live)}</div>}
          {report.retry && <div>首次提案已自动重试一次。{report.retry}</div>}
          <div>
            {report.requests} 次请求 · {report.durationMs} ms
            {report.status > 0 && ' · HTTP ' + report.status}
            {!!report.tools?.length && ' · ' + report.tools.join(' → ')}
            {report.code && ' · ' + report.code}
          </div>
        </div>
      )}
      <RunLink id={traceId} newTab />
    </section>
  )
}
