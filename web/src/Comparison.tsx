import { useEffect, useRef, useState } from 'react'
import { ChevronDown, Play, Square } from 'lucide-react'
import { api, labels, Modal, money, RunLink, runStatuses } from './shared'
import type { Status } from './types'
import './comparison.css'
import { type Selection, type Session, allowedEfforts, efforts } from './ModelSettings'
import { variants, switchPreset, type ModelRoute } from './ModelPicker'

type Facts = {
  mode: string
  status: Status
  items: number
  sku?: string
  qty?: number
  unitFen?: number
  totalFen: number
  pending: boolean
  warning: boolean
  followUp?: string
  awaitCustomer?: boolean
  lookup?: string
  priceDate?: string
}
type Usage = {
  promptTokens?: number
  completionTokens?: number
  durationMs: number
  modelCalls: number
  toolCalls: number
  toolErrors: number
  usageReports: number
  totalTokens?: number
}
type Summary = Usage & {
  businessPassed: number
  proposalsAccepted: number
  acceptedAndCorrect: number
  fallbacks: number
}
type Attempt = {
  facts: Facts
  issues?: string[]
  replyOK: boolean
  businessOK: boolean
  proposalAccepted: boolean
  trace: Usage & {
    status: string
    code?: string
    spans?: {
      id: string
      kind: string
      name: string
      status: string
      code?: string
      round?: number
      httpStatus?: number
      durationMs: number
    }[]
  }
}
type Pair = {
  name: string
  syntheticInput: string
  expected: Facts
  local: Attempt
  assisted: Attempt
  scriptMatched?: boolean
}
export type ComparisonData = {
  suite: string
  mode: 'live' | 'scripted'
  requested: number
  attempted: number
  ok: boolean
  stopReason?: string
  local: Summary
  assisted: Summary
  cases: Pair[]
}

const modes: Record<string, string> = { new: '新询价', update: '改单', followup: '跟进', simulate: '试算' }
const lookups: Record<string, string> = { matched: '已匹配', missing: '无匹配', conflict: '价格冲突' }
const stopReasons: Record<string, string> = {
  partial: '部分降级',
  analysis: '执行中断',
  provider: '模型服务异常',
  timeout: '运行超时',
  cancelled: '已取消',
}
const metrics: Record<keyof Facts, string> = {
  mode: '意图',
  status: '报价状态',
  items: '商品项数',
  sku: '货号',
  qty: '数量',
  unitFen: '单价',
  totalFen: '合计',
  pending: '待确认项',
  warning: '风险提醒',
  followUp: '跟进日期',
  awaitCustomer: '主动联系方',
  lookup: '查价结果',
  priceDate: '查价日期',
}

function facts(v: Facts) {
  if (!v.mode) return '未生成有效结果'
  return [
    modes[v.mode] || v.mode,
    labels[v.status] || v.status,
    v.sku ? v.sku + ' × ' + v.qty : v.items + ' 项商品',
    v.unitFen !== undefined && '单价 ' + money(v.unitFen, true),
    !!v.items && '合计 ' + money(v.totalFen, true),
    v.pending && '需确认',
    v.warning && '有风险提醒',
    v.lookup && [v.priceDate, lookups[v.lookup] || v.lookup].filter(Boolean).join(' '),
    v.awaitCustomer && '等客户主动联系',
    v.followUp && (v.awaitCustomer ? '内部提醒 ' : '跟进 ') + v.followUp,
  ]
    .filter(Boolean)
    .join(' · ')
}
function differences(left: Facts, right: Facts) {
  return (Object.keys(metrics) as (keyof Facts)[])
    .filter((key) => left[key] !== right[key])
    .map((key) => metrics[key])
}
function Outcome({ label, value, expected }: { label: string; value: Attempt; expected: Facts }) {
  const failed = value.trace.status === 'error' || value.trace.status === 'cancelled'
  const diff = differences(value.facts, expected)
  return (
    <div>
      <dt>{label}</dt>
      <dd>
        {facts(value.facts)}
        {!failed && (
          <small>
            回复检查{value.replyOK ? '通过' : '未通过'}
            {!value.issues?.length && diff.length > 0 && ' · 偏离预期的字段有' + diff.join('、')}
          </small>
        )}
        {!!value.issues?.length && <small className="compare-issues">{value.issues.join(' · ')}</small>}
      </dd>
    </div>
  )
}
function tokenUsage(usage: Usage) {
  if (!usage.modelCalls) return '未请求模型'
  if (!usage.usageReports) return '用量未上报'
  return (
    (usage.totalTokens ?? 0).toLocaleString('zh-CN') +
    ' Token' +
    (usage.usageReports < usage.modelCalls ? '（仅统计 ' + usage.usageReports + ' 次上报）' : '')
  )
}
const elapsed = (v: number) =>
  (v > 0 && v < 0.01 ? '<0.01' : v.toLocaleString('zh-CN', { maximumFractionDigits: 2 })) + ' ms'
function ComparisonCase({ row, live }: { row: Pair; live: boolean }) {
  const { assisted, local, expected } = row
  const trace = assisted.trace
  const tools = trace.spans?.filter((step) => step.kind === 'tool') || []
  const requests = trace.spans?.filter((step) => step.kind === 'model') || []
  const status = trace.status
  const diff = differences(local.facts, assisted.facts)
  if (local.replyOK !== assisted.replyOK) diff.push('回复检查')
  return (
    <details className="comparison-case">
      <summary>
        <span>
          <b>{row.name}</b>
          <small>{row.syntheticInput}</small>
        </span>
        <span className="compare-verdict">
          <span data-ok={local.businessOK}>本地{local.businessOK ? '通过' : '未通过'}</span>
          <span data-ok={assisted.businessOK}>辅助{assisted.businessOK ? '通过' : '未通过'}</span>
        </span>
        <span className="run-status" data-status={status}>
          {assisted.proposalAccepted
            ? '提案已采纳'
            : status === 'success'
              ? '未采纳'
              : runStatuses[status] || status}
        </span>
        <ChevronDown size={15} aria-hidden />
      </summary>
      <div className="compare-details">
        <dl>
          <div>
            <dt>预期</dt>
            <dd>{facts(expected)}</dd>
          </div>
          <Outcome label="本地规则" value={local} expected={expected} />
          <Outcome label="模型辅助" value={assisted} expected={expected} />
          <div>
            <dt>结果差异</dt>
            <dd>{diff.length ? diff.join('、') : '两组的报价字段和回复检查结果一致'}</dd>
          </div>
          <div>
            <dt>工具路径</dt>
            <dd>
              {tools.length
                ? tools.map((step, i) => (
                    <span key={step.id}>
                      {i > 0 && ' → '}
                      <code>{step.name}</code> {runStatuses[step.status] || step.status}
                      {step.code && '（' + step.code + '）'}
                    </span>
                  ))
                : '未调用工具'}
              <small>
                {trace.code && '诊断码 ' + trace.code + ' · '}
                {!live &&
                  row.scriptMatched !== undefined &&
                  (row.scriptMatched ? '符合预设调用结果' : '与预设调用结果不符')}
              </small>
            </dd>
          </div>
          <div>
            <dt>{live ? '模型请求' : '模拟请求'}</dt>
            <dd>
              {trace.modelCalls} 次{live && ' · ' + tokenUsage(trace)}
              {!!requests.length && (
                <small>
                  {requests
                    .map((step) =>
                      [
                        '第 ' + step.round + ' 轮',
                        step.httpStatus && 'HTTP ' + step.httpStatus,
                        step.code,
                        elapsed(step.durationMs),
                      ]
                        .filter(Boolean)
                        .join(' ')
                    )
                    .join(' · ')}
                </small>
              )}
            </dd>
          </div>
        </dl>
      </div>
    </details>
  )
}

export function ComparisonReport({ report, traceId }: { report: ComparisonData; traceId?: string }) {
  const { local, assisted, attempted } = report
  const live = report.mode === 'live'
  return (
    <section className="comparison-report" data-mode={report.mode} aria-label="规则与模型对照结果">
      <div className="actions">
        <h3>{live ? '真实模型对照' : '模拟对照'}结果</h3>
        <span>
          已运行 {attempted} / {report.requested} 例
        </span>
        <small>{report.suite}</small>
        <div className="grow" />
        <RunLink id={traceId} newTab />
      </div>
      {!report.ok && (
        <div role="status" className="warning">
          {report.stopReason
            ? '本次对照已中止 · ' + (stopReasons[report.stopReason] || report.stopReason)
            : live && !assisted.proposalsAccepted
              ? '未采纳任何真实模型提案，请展开用例核对原因。'
              : '对照未通过，请展开用例查看业务结果和工具路径。'}
        </div>
      )}
      <dl className="compare-counts" aria-label="已运行样例统计">
        <div>
          <dt>本地业务通过</dt>
          <dd>
            {local.businessPassed} / {attempted}
          </dd>
        </div>
        <div>
          <dt>辅助业务通过</dt>
          <dd>
            {assisted.businessPassed} / {attempted}
          </dd>
        </div>
        <div>
          <dt>提案采纳且正确</dt>
          <dd>
            {assisted.acceptedAndCorrect} / {attempted}
          </dd>
        </div>
        <div>
          <dt>降级次数</dt>
          <dd>{assisted.fallbacks}</dd>
        </div>
      </dl>
      <p>
        辅助业务通过包含降级后由本地规则答对的样例。共采纳 {assisted.proposalsAccepted}{' '}
        份提案，正确性按固定的报价字段和回复规则判断。
      </p>
      <p>
        {live ? '只反映本次合成样例的表现。' : '使用预设模型响应，含故障样例，不计入真实模型用量。'}
        {live ? '模型请求' : '模拟请求'} {assisted.modelCalls} 次 · 工具 {assisted.toolCalls} 次 · 工具异常{' '}
        {assisted.toolErrors} 次{live && ' · ' + tokenUsage(assisted)}
      </p>
      {report.cases?.map((row, i) => (
        <ComparisonCase key={i} row={row} live={live} />
      ))}
    </section>
  )
}

type LiveLimit = 1 | 4 | 8
type Options =
  { live: false; limit: 8 } | { live: true; limit: LiveLimit; confirmed: true; route?: ModelRoute }
type Rates = { input: string; output: string }
type Sample = { title: string; traceId: string; report: ComparisonData; estimate?: number }
function cost(u: Usage, rates?: Rates) {
  if (
    !rates?.input.trim() ||
    !rates.output.trim() ||
    !u.modelCalls ||
    u.modelCalls !== u.usageReports ||
    u.promptTokens === undefined ||
    u.completionTokens === undefined
  )
    return
  const i = Number(rates.input),
    o = Number(rates.output)
  if (i < 0 || o < 0 || !Number.isFinite(i + o)) return
  return (u.promptTokens * i + u.completionTokens * o) / 1000000
}

function LiveDialog({
  close,
  confirm,
}: {
  close: () => void
  confirm: (limit: LiveLimit, route?: ModelRoute, rates?: Rates) => void
}) {
  const [info, put] = useState<Session>()
  const [target, pick] = useState<Selection>()
  const [rates, price] = useState<Rates>({ input: '', output: '' })
  const base = info?.selection
  const provider = info?.providers?.find((x) => x.id === base?.provider)
  const [active, enable] = useState<boolean>()
  const [name, setModel] = useState('')
  const [error, fail] = useState('')
  const [limit, setLimit] = useState<LiveLimit>(1)
  useEffect(() => {
    // This read is scoped to the current login. A configured server model
    // alone is never sufficient to enable paid calls from this screen.
    const controller = new AbortController()
    api<Session>('deepseek', undefined, undefined, controller.signal)
      .then((session) => {
        if (!controller.signal.aborted) {
          put(session)
          pick(session.selection)
          setModel(session.selection?.model || '已连接模型')
          enable(session.active === true)
        }
      })
      .catch((e: Error) => {
        if (!controller.signal.aborted) fail(e.message)
      })
    return () => controller.abort()
  }, [])
  return (
    <Modal title="真实模型对照" close={close}>
      {error ? (
        <div role="alert" className="warning">
          {error}
        </div>
      ) : active === undefined ? (
        <p role="status">正在检查本次登录的模型连接…</p>
      ) : !active ? (
        <p>
          当前登录会话未启用模型。请到工作区设置选择模型，勾选「测试通过后，在当前登录会话中启用模型」，再点击「测试并连接」。
        </p>
      ) : (
        <>
          <p>
            将通过当前登录会话的 {target?.model || name}{' '}
            运行对照。只发送合成样例，不发送工作区客户和报价数据。
          </p>
          {provider && base && target && (
            <div className="compare-picks">
              <label>
                评测模型
                <select
                  className="field"
                  value={target.model}
                  onChange={(e) => {
                    pick(switchPreset(provider, base, e.target.value))
                    price({ input: '', output: '' })
                  }}
                >
                  {variants(provider, base).map((id) => (
                    <option key={id}>{id}</option>
                  ))}
                </select>
              </label>
              <label>
                评测推理强度
                <select
                  className="field"
                  value={target.effort}
                  onChange={(e) => pick({ ...target, effort: e.target.value })}
                >
                  {allowedEfforts(provider, target.model).map((id) => (
                    <option key={id} value={id}>
                      {efforts[id]}
                    </option>
                  ))}
                </select>
              </label>
              <label>
                输入单价（元 / 百万 Token）
                <input
                  className="field"
                  min="0"
                  type="number"
                  placeholder="选填"
                  value={rates.input}
                  onChange={(e) => price({ ...rates, input: e.target.value })}
                />
              </label>
              <label>
                输出单价（元 / 百万 Token）
                <input
                  className="field"
                  min="0"
                  type="number"
                  placeholder="选填"
                  value={rates.output}
                  onChange={(e) => price({ ...rates, output: e.target.value })}
                />
              </label>
            </div>
          )}
          <label className="compare-limit">
            真实对照样本数
            <select
              className="field compact"
              aria-label="真实对照样本数"
              value={limit}
              onChange={(e) => setLimit(Number(e.target.value) as LiveLimit)}
            >
              {[1, 4, 8].map((n) => (
                <option key={n} value={n}>
                  {n} 例
                </option>
              ))}
            </select>
          </label>
          <div className="warning" role="status">
            总时限 60 秒，最多发起 {limit * 5} 次模型请求，可能产生费用。停止后，已发出的请求仍可能计费。
          </div>
        </>
      )}
      <div className="actions compare-controls">
        <button className="btn" onClick={close}>
          取消
        </button>
        {active === false && (
          <a className="btn primary" href="#settings">
            前往工作区设置
          </a>
        )}
        {active === true && (
          <button
            className="btn primary"
            onClick={() =>
              confirm(limit, base && target ? { base, target, mode: 'direct' } : undefined, rates)
            }
          >
            确认运行真实对照
          </button>
        )}
      </div>
    </Modal>
  )
}

export default function Comparison() {
  const [samples, remember] = useState<Sample[]>([])
  const [configuring, configure] = useState(false)
  const [busy, running] = useState<'scripted' | 'live'>()
  const [failure, fail] = useState('')
  const [stopped, stopNote] = useState('')
  const [result, finish] = useState<{ report: ComparisonData; traceId: string }>()
  const current = useRef<AbortController | null>(null)
  useEffect(
    () => () => {
      current.current?.abort()
      current.current = null
    },
    []
  )
  function stop() {
    if (!current.current) return
    current.current.abort()
    current.current = null
    running(undefined)
    stopNote('已停止对照，不会自动重试。' + (busy === 'live' ? '已发出的模型请求仍可能计费。' : ''))
  }
  // Only explicit actions reach this handler. Never re-submit when a
  // request fails, a tab becomes visible or the session changes.
  async function run(options: Options, rates?: Rates) {
    if (current.current) return
    const controller = new AbortController()
    current.current = controller
    configure(false)
    finish(undefined)
    fail('')
    stopNote('')
    running(options.live ? 'live' : 'scripted')
    let traceId = ''
    try {
      const report = await api<ComparisonData>(
        'compare',
        options,
        (id) => {
          traceId = id
        },
        controller.signal
      )
      if (current.current === controller) {
        finish({ report, traceId })
        if (options.live && report.mode === 'live') {
          const target = options.route?.target
          const title = target ? target.model + ' · ' + efforts[target.effort] : '已连接模型'
          remember((rows) =>
            [{ title, traceId, report, estimate: cost(report.assisted, rates) }, ...rows].slice(0, 6)
          )
        }
      }
    } catch (e) {
      if (current.current === controller) fail((e as Error).message)
    } finally {
      if (current.current === controller) {
        current.current = null
        running(undefined)
      }
    }
  }
  return (
    <section className="panel comparison" aria-label="规则与模型对照">
      <div className="compare-header">
        <div>
          <h2>规则与模型对照</h2>
          <p>对同一组询价分别运行本地规则和模型辅助。模拟对照使用 8 个合成样例和预设响应，不调用外部模型。</p>
        </div>
        <div className="actions">
          {busy ? (
            <>
              <span role="status">{busy === 'live' ? '真实模型对照中…' : '模拟对照中…'}</span>
              <button className="btn" onClick={stop}>
                <Square size={12} fill="currentColor" />
                停止对照
              </button>
            </>
          ) : (
            <>
              <button className="btn" onClick={() => run({ live: false, limit: 8 })}>
                <Play />
                运行模拟对照
              </button>
              <button className="btn" aria-haspopup="dialog" onClick={() => configure(true)}>
                真实模型对照
              </button>
            </>
          )}
        </div>
      </div>
      {configuring && (
        <LiveDialog
          close={() => configure(false)}
          confirm={(limit, route, rates) => run({ live: true, limit, confirmed: true, route }, rates)}
        />
      )}
      {failure && (
        <div className="warning" role="alert">
          {failure}
        </div>
      )}
      {stopped && (
        <div className="warning" role="status">
          {stopped}{' '}
          <a className="link" href="#logs">
            查看运行记录
          </a>
        </div>
      )}
      {!!samples.length && (
        <section className="live-history">
          <h3>本页最近的真实对照</h3>
          <p>
            用相同样本数比较各次结果。估算按填写的单价计算，未计缓存折扣，用量不完整时留空。离开本页后可从运行记录查看各次明细。
          </p>
          <div>
            <table>
              <thead>
                <tr>
                  <th>模型与推理</th>
                  <th>完成 / 计划</th>
                  <th>正确采纳</th>
                  <th>回退</th>
                  <th>耗时</th>
                  <th>Token</th>
                  <th>估算费用</th>
                </tr>
              </thead>
              <tbody>
                {samples.map(({ traceId, report: r, title, estimate }) => (
                  <tr key={traceId}>
                    <td>
                      <a href={'#logs/' + traceId}>{title}</a>
                    </td>
                    <td>
                      {r.attempted} / {r.requested}
                    </td>
                    <td>{r.assisted.acceptedAndCorrect}</td>
                    <td>{r.assisted.fallbacks}</td>
                    <td>{(r.assisted.durationMs / 1000).toFixed(1)} s</td>
                    <td>{tokenUsage(r.assisted)}</td>
                    <td>{estimate === undefined ? '—' : '¥' + estimate.toFixed(6)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}
      {result && <ComparisonReport report={result.report} traceId={result.traceId} />}
    </section>
  )
}
