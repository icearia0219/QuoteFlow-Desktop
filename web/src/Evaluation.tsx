import { useState } from 'react'
import { Play, RotateCw, Check, X } from 'lucide-react'
import { api, Nothing, RunLink, RunStatus } from './shared'
import Comparison from './Comparison'

type Counts = { modelCalls: number; toolCalls: number; toolErrors: number }
export type TrajectoryReport = Counts & {
  total: number
  passed: number
  fallbacks: number
  cases: (Counts & {
    name: string
    expected: string
    actual: string
    ok: boolean
    tools: string[]
    status: string
    code?: string
  })[]
}

export function Trajectory({ report }: { report: TrajectoryReport }) {
  const [failed, set] = useState(false)
  const rows = report.cases.filter((c) => !failed || !c.ok)
  return (
    <details className="panel trajectory">
      <summary>
        <b>离线轨迹评测</b>　通过 {report.passed} / {report.total}
      </summary>
      <div className="trajectory-description">
        <p>
          使用预设的模型响应，检查工具调用顺序、次数、校验与降级。异常次数包含刻意注入并被拦截的无效调用。结果不代表真实模型的表现。
        </p>
        <div className="actions">
          <span>模拟模型请求 {report.modelCalls} 次</span>
          <span>工具调用 {report.toolCalls} 次</span>
          <span>工具异常 {report.toolErrors} 次</span>
          <span>降级 {report.fallbacks} 次</span>
          <div className="grow" />
          <button aria-pressed={failed} className="link" onClick={() => set(!failed)}>
            {failed ? '查看全部轨迹用例' : '只看未通过的轨迹用例'}
          </button>
        </div>
      </div>
      <div className="scroll">
        <table className="list trajectory-table">
          <thead>
            <tr>
              <th>用例</th>
              <th>期望</th>
              <th>实际执行</th>
              <th>工具路径</th>
              <th>结果</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((c, i) => (
              <tr className="trajectory-case" key={i}>
                <td>{c.name}</td>
                <td>{c.expected}</td>
                <td>
                  <RunStatus status={c.status} /> {c.code && <code>{c.code}</code>}
                  <p>{c.actual}</p>
                </td>
                <td>
                  <code>{c.tools?.join(' → ') || '未调用'}</code>
                  <small>
                    模型 {c.modelCalls} 次 · 工具 {c.toolCalls} 次 · 异常 {c.toolErrors} 次
                  </small>
                </td>
                <td>
                  <RunStatus status={c.ok ? 'success' : 'error'} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {!rows.length && <Nothing>没有未通过的轨迹用例</Nothing>}
    </details>
  )
}
type Report = {
  trajectory?: TrajectoryReport
  passed: number
  total: number
  durationMs: number
  cases: { input: string; actual: string; expected: string; ok: boolean; group: string }[]
}
export default function Evaluation() {
  const [report, set] = useState<Report>(),
    [traceId, setTraceId] = useState(''),
    [busy, work] = useState(false),
    [error, fail] = useState(''),
    [group, filter] = useState(''),
    [onlyFailed, only] = useState(false)
  async function run() {
    fail('')
    work(true)
    set(undefined)
    setTraceId('')
    try {
      set(await api<Report>('eval', {}, setTraceId))
    } catch (e) {
      fail((e as Error).message)
    } finally {
      work(false)
    }
  }
  const rows = report?.cases.filter((c) => (!group || group === c.group) && (!onlyFailed || !c.ok))
  return (
    <>
      <div className="heading">
        <div>
          <h1>评测中心</h1>
          <p>离线评测用固定样例验证报价规则和工具调用流程，不读取工作区业务数据，也不调用外部模型。</p>
        </div>
        <button className="btn primary" onClick={run} disabled={busy}>
          {report ? <RotateCw /> : <Play />}
          {busy ? '评测中…' : report ? '重新评测' : '运行离线评测'}
        </button>
      </div>
      <Comparison />
      {error && <div className="warning">{error}</div>}
      {report?.trajectory && <Trajectory report={report.trajectory} />}
      {report ? (
        <section className="panel">
          <div className="toolbar">
            <h2>
              业务回归　通过 {report.passed} / {report.total}　<small>{report.durationMs} ms</small>
            </h2>
            <div className="actions">
              <RunLink id={traceId} newTab />
              <label className="inline">
                <input type="checkbox" checked={onlyFailed} onChange={(e) => only(e.target.checked)} />
                只看失败
              </label>
              <select
                className="field compact"
                aria-label="评测分组"
                value={group}
                onChange={(e) => filter(e.target.value)}
              >
                <option value="">所有场景</option>
                {Array.from(new Set(report.cases.map((c) => c.group))).map((g) => (
                  <option key={g}>{g}</option>
                ))}
              </select>
            </div>
          </div>
          <div className="scroll">
            <table className="list evaluation">
              <thead>
                <tr>
                  <th>客户消息</th>
                  <th>分组</th>
                  <th>期望</th>
                  <th>实际</th>
                  <th>结果</th>
                </tr>
              </thead>
              <tbody>
                {rows?.map((c, i) => (
                  <tr key={i}>
                    <td>{c.input}</td>
                    <td>{c.group}</td>
                    <td>{c.expected}</td>
                    <td>{c.actual}</td>
                    <td>{c.ok ? <Check size={16} /> : <X size={16} color="#c34026" />}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {!rows?.length && <Nothing>没有符合条件的用例</Nothing>}
        </section>
      ) : (
        <div className="panel pad settings">
          <h2>报价业务回归测试</h2>
          <p>
            覆盖对客回复、商品规格、阶梯定价、多轮补充、改单与试算、折扣、跟进计划和交期。运行后选择「对客回复」，可逐条查看客户原话、核对要求和实际答复。
          </p>
          <h2>离线轨迹评测</h2>
          <p>用预设的模型响应检查工具调用、校验和异常处理。展开评测结果可逐条对照期望与实际执行路径。</p>
        </div>
      )}
    </>
  )
}
