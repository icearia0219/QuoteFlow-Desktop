import { useEffect, useState, type ReactNode } from 'react'
import { ArrowLeft, ChevronLeft, ChevronRight, Copy, Download, RefreshCw, Search } from 'lucide-react'
import {
  api,
  downloadBlob,
  money,
  nav,
  Nothing,
  roleLabels,
  RunStatus,
  runStatuses,
  type Props,
} from './shared'
import type { Role } from './types'
import { Trajectory, type TrajectoryReport } from './Evaluation'
import { ComparisonReport, type ComparisonData } from './Comparison'
import './runs.css'

type Usage = { promptTokens?: number; completionTokens?: number; totalTokens?: number }
type Step = Usage & {
  id: string
  status: string
  code?: string
  durationMs: number
  httpStatus?: number
}
type Span = Step & {
  parentId?: string
  kind: string
  name: string
  offsetMs: number
  round?: number
  items?: number
  usageReported?: boolean
}
type Run = Step & {
  routing?: string
  provider?: string
  model?: string
  effort?: string
  operation: string
  recovered?: boolean
  committed?: boolean
  startedAt: string
  spans?: Span[]
  promptVersion?: string
  usageReports: number
  modelCalls: number
  toolCalls: number
  toolErrors: number
  actorId?: string
  actorRole?: Role
  customerId?: string
  quoteId?: string
  messageId?: string
  orderId?: string
  version?: number
  engine?: string
  mode?: string
  itemCount: number
  questionCount: number
  warningCount: number
  totalFen: number
  parentTraceId?: string
  action?: string
  comparison?: ComparisonData
  evaluation?: {
    suite: string
    total: number
    passed: number
    failedCases?: number[]
    trajectory: TrajectoryReport
  }
}
type Page = {
  pendingTraces: number
  items: Run[]
  total: number
  skipped: number
  page: number
  limit: number
}
type Context = Pick<Props, 's' | 'notify'>

const operations: Record<string, string> = {
  login: '登录',
  logout: '退出登录',
  demo: '进入演示',
  register: '注册',
  analyze: '询价解析',
  review: '原消息核对',
  deepseek: '模型连接',
  personal_backup: '个人备份与恢复',
  eval: '离线评测',
  compare: '规则与模型对照',
  quote: '报价变更',
  order: '订单履约',
  receivable: '收款约定',
  receivable_export: '应收对账导出',
  receivable_list: '应收查询',
  stock: '库存管理',
  stock_history: '库存流水',
  message: '客户消息',
  channel: '渠道收发',
  reminders: '站内提醒',
  wechat_lab: '微信客服模拟',
  chat: '会话接待',
  conversation: '会话辅助',
  customer_preference: '客户记忆',
  visitor: '网页留言',
  mail_preview: '预览邮件',
  export: '报价导出',
  customer: '客户维护',
  product: '商品维护',
  catalog_import: '商品导入',
  catalog_export: '商品导出',
  inquiry_import: '询价表导入',
  inquiry_export: '询价模板下载',
  inquiry_resume: '恢复询价',
  inquiry_discard: '移除待续询价',
  invite: '成员邀请',
}
const actions: Record<string, string> = {
  done: '结束本轮跟进',
  capture: '录入客户消息',
  wechat_receive: '模拟客户来信',
  wechat_reply: '模拟回复',
  scheduler: '后台检查提醒',
  scan: '立即检查提醒',
  read: '标为已读',
  snooze: '稍后提醒',
  restore: '恢复未读',
  chat_new: '创建会话',
  sync: '同步收件',
  assign: '核对并录入',
  ignore: '忽略来信',
  deliver: '提交渠道回复',
  resolve: '核对发送结果',
  chat_take: '接管会话',
  chat_release: '释放会话',
  chat_reply: '发送网页回复',
  chat_close: '结束会话',
  chat_message: '客户留言',
  chat_renew: '更新邀请',
  draft_reply: '保存回复草稿',
  record_reply: '登记已回复',
  archive_message: '归档消息',
  reopen_message: '恢复消息',
  restock: '采购入库',
  count: '库存盘点',
  threshold: '设置安全库存',
  draft: '核对收款话术',
  probe: '测试连接',
  enable: '测试并连接',
  disconnect: '断开连接',
  preview: '预览导入',
  create: '转为订单',
  receive: '登记收款',
  ship: '登记发货',
  cancel: '取消订单',
  approve: '审核通过',
  reject: '退回草稿',
  submit: '提交审核',
  sent: '标记已发送',
  won: '标记已成交',
  lost: '标记未成交',
  followup: '调整跟进',
  save: '保存报价',
}
const modes: Record<string, string> = {
  simulate: '价格试算',
  followup: '跟进',
  update: '修订报价',
  new: '新建报价',
}
const steps: Record<string, string> = {
  ...operations,
  wechat_receive: '模拟客户来信',
  wechat_reply: '模拟客服回复',
  update_reminders: '更新站内提醒',
  scan_due: '检查到期事项',
  pull_email: '拉取邮件',
  pull_wecom: '拉取微信客服消息',
  send_email: '提交邮件',
  send_wecom: '提交微信客服回复',
  preview_eml: '提取邮件纯文本',
  verify_probe: '测试报价核验',
  verify_model_suggestion: '核对模型建议与本地明细',
  read_workspace: '读取工作区',
  update_workspace: '更新工作区',
  offline_suite: '离线评测套件',
  compare_live: '真实模型对照',
  compare_scripted: '模拟对照',
  validate_input: '校验输入',
  parse_local: '本地解析',
  interpret: '模型解析',
  build_context: '准备上下文',
  chat: '模型请求',
  search_products: '查询商品',
  previous_quotes: '查询历史报价',
  compare_options: '分档核价',
  propose: '提交提案',
  unknown: '未知工具',
  validate_proposal: '校验提案',
  tool_budget: '检查调用次数',
  correct_proposal: '纠正提案',
  build_quote: '生成报价',
  dated_price: '核对指定日期价格',
  check_items: '检查商品明细',
  compose_reply: '生成回复',
}
const codes: Record<string, string> = {
  ...modes,
  invalid_endpoint: '模型地址无效',
  stale: '记录已被更新',
  expired: '待续询价已过期',
  already_used: '待续询价已处理',
  session: '登录状态无效',
  denied: '权限不足',
  validation: '校验未通过',
  read: '读取失败',
  persist: '写入失败',
  internal: '服务异常',
  panic: '服务异常',
  probe_failed: '连接测试未通过',
  regression: '评测未通过',
  comparison_busy: '此会话正在测试或评测',
  confirmation_required: '尚未确认本次真实请求',
  connection_required: '当前会话未启用模型',
  partial: '部分降级',
  analysis: '执行中断',
  missing_message: '缺少客户消息',
  customer_mismatch: '客户不匹配',
  cancelled: '请求已取消',
  timeout: '请求超时',
  repeat_tool: '重复调用工具',
  query: '查询词无效',
  schema: '参数格式错误',
  unexpected_tool: '工具或顺序错误',
  limit: '已达调用上限',
  no_match: '商品未命中',
  matched: '已匹配',
  missing: '未找到记录',
  conflict: '当日存在不同单价',
  questions: '仍有待确认项',
  no_tool: '未调用工具',
  truncated: '响应截断',
  response: '响应解析失败',
  invalid_call: '调用格式错误',
  sku: '货号校验失败',
  evidence: '原文依据不符',
  missing_item: '遗漏商品',
  quantity: '数量或单位错误',
  action: '调整方式错误',
  amount: '金额不符',
  provider: '模型服务异常',
}
const timestamp = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai',
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
})
function ms(value: number) {
  return (
    (value > 0 && value < 0.01 ? '<0.01' : value.toLocaleString('zh-CN', { maximumFractionDigits: 2 })) +
    ' ms'
  )
}
const deskActions: Record<string, Record<string, string>> = {
  conversation: {
    prepare_quote: '从会话核对报价',
    review_saved: '核对已保存的报价',
    suggest: '生成会话建议',
    model: '使用个人模型核对',
    draft: '保存个人草稿',
    seen: '会话已读',
    retry: '重新核价',
    select: '选择关联报价',
    pause: '暂停辅助',
    resume: '恢复辅助',
    enable: '启用工作区辅助',
    disable: '停用工作区辅助',
  },
  customer_preference: {
    create: '新增客户偏好',
    confirm: '记住偏好',
    replace: '替换偏好',
    undo_replace: '撤销偏好替换',
    override: '本范围使用新偏好',
    ignore: '忽略偏好',
    once: '仅本次使用偏好',
    forget: '忘记偏好',
    link_source: '关联偏好原话',
    unlink_source: '解除偏好原话关联',
  },
}
const personalActions: Record<string, string> = {
  submit: '转为待确认',
  approve: '本人确认报价',
  confirm: '本人确认报价',
  reject: '本人退回草稿',
}
function title(r: Run, personal?: boolean) {
  if (personal && r.operation === 'quote' && r.action && personalActions[r.action])
    return personalActions[r.action]
  if (r.action && deskActions[r.operation])
    return deskActions[r.operation][r.action] || operations[r.operation]
  return (r.action && actions[r.action]) || operations[r.operation] || r.operation
}
function tokens(r: Run) {
  if (!r.modelCalls) return '—'
  if (!r.usageReports) return '未上报'
  return (r.totalTokens ?? 0).toLocaleString('zh-CN') + (r.usageReports < r.modelCalls ? '（部分）' : '')
}
function actor(r: Run, s: Context['s']) {
  if (!r.actorId) return '未记录'
  const name = r.actorId === s.user.id ? s.user.name : s.logs.find((l) => l.actorId === r.actorId)?.actorName
  const role = !s.user.personal && r.actorRole && roleLabels[r.actorRole]
  return [name, name === role ? undefined : role].filter(Boolean).join(' · ') || r.actorId
}
function Code({ code }: { code: string }) {
  const explanation = codes[code]
  return (
    <small className="run-code">
      {explanation && explanation + ' · '}
      <code>{code}</code>
    </small>
  )
}

// Ignore responses from a previous filter or route; searching never replays a mutation.
function useRead<T>(path: string, delay = 0) {
  const [revision, refresh] = useState(0)
  const [snapshot, set] = useState<{ path: string; revision: number; data?: T; error?: string }>()
  useEffect(() => {
    if (!path) return
    let active = true
    const timer = window.setTimeout(() => {
      api<T>(path)
        .then((data) => {
          if (active) set({ path, revision, data })
        })
        .catch((e: Error) => {
          if (active) set({ path, revision, error: e.message })
        })
    }, delay)
    return () => {
      active = false
      clearTimeout(timer)
    }
  }, [path, revision, delay])
  const ready = snapshot?.path === path && snapshot.revision === revision
  return {
    data: ready ? snapshot.data : undefined,
    error: ready ? snapshot.error : undefined,
    refresh: () => refresh((v) => v + 1),
  }
}

export default function Runs({ id, s, notify, business }: Context & { id?: string; business: ReactNode }) {
  const [filters, setFilters] = useState({ query: '', status: '', operation: '' })
  const [page, setPage] = useState(1)
  function filter(changes: Partial<typeof filters>) {
    setPage(1)
    setFilters({ ...filters, ...changes })
  }
  const params = new URLSearchParams({
    ...filters,
    query: filters.query.trim(),
    page: String(page),
    limit: '25',
  })
  const { data, error, refresh } = useRead<Page>(id ? '' : 'traces?' + params, filters.query ? 230 : 0)
  if (id && id !== 'business') {
    return (
      <RunDetail
        key={id}
        id={id}
        s={s}
        notify={notify}
        related={() => {
          filter({ query: id, operation: '', status: '' })
          nav('logs')
        }}
      />
    )
  }
  const history = id === 'business'
  const active = !!(filters.query || filters.operation || filters.status)
  return (
    <>
      <div className="heading">
        <div>
          <h1>运行记录</h1>
          <p>按北京时间显示。请求轨迹记录执行步骤、耗时和用量，客户原话见业务日志。</p>
        </div>
        {!history && (
          <button className="btn" onClick={refresh} disabled={!data && !error}>
            <RefreshCw />
            刷新
          </button>
        )}
      </div>
      <div className="tabs run-tabs" role="group" aria-label="运行记录类别">
        <button aria-pressed={!history} className={history ? '' : 'chosen'} onClick={() => nav('logs')}>
          请求轨迹
        </button>
        <button
          aria-pressed={history}
          className={history ? 'chosen' : ''}
          onClick={() => nav('logs/business')}
        >
          业务日志
        </button>
      </div>
      {history ? (
        business
      ) : (
        <section className="panel run-list" aria-label="请求轨迹">
          <div className="toolbar">
            <label className="search">
              <Search size={16} />
              <input
                type="search"
                aria-label="搜索轨迹"
                placeholder="搜索轨迹、消息、订单、报价、客户、操作人 ID 或错误码"
                spellCheck={false}
                maxLength={80}
                value={filters.query}
                onChange={(e) => filter({ query: e.target.value })}
              />
            </label>
            <select
              aria-label="操作类型"
              className="field compact"
              value={filters.operation}
              onChange={(e) => filter({ operation: e.target.value })}
            >
              <option value="">全部操作</option>
              {Object.entries(operations).map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </select>
            <select
              aria-label="运行状态"
              className="field compact"
              value={filters.status}
              onChange={(e) => filter({ status: e.target.value })}
            >
              <option value="">全部状态</option>
              {Object.entries(runStatuses).map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </select>
            {active && (
              <button className="link" onClick={() => filter({ query: '', status: '', operation: '' })}>
                清除筛选
              </button>
            )}
          </div>
          {error ? (
            <div className="warning" role="alert">
              {error}
            </div>
          ) : !data ? (
            <div role="status">
              <Nothing>正在读取轨迹…</Nothing>
            </div>
          ) : (
            <>
              {data.pendingTraces > 0 && (
                <div className="warning pending-traces" role="status">
                  还有 {data.pendingTraces}{' '}
                  条运行轨迹待补写。业务已保存，可点击「刷新」重试补写，无需重复提交。
                </div>
              )}
              {data.skipped > 0 && (
                <div className="warning" role="status">
                  已跳过 {data.skipped} 条无法读取的记录，结果可能不完整。
                </div>
              )}
              {data.items.length ? (
                <>
                  <div className="run-grid run-head" aria-hidden="true">
                    <span>操作 / Trace ID</span>
                    <span>状态</span>
                    <span>开始时间 / 操作人</span>
                    <span>耗时</span>
                    <span>模型 / 工具</span>
                    <span>Token</span>
                  </div>
                  {data.items.map((r) => (
                    <button
                      type="button"
                      className="run-grid run-entry"
                      key={r.id}
                      data-trace-id={r.id}
                      onClick={() => nav('logs/' + r.id)}
                    >
                      <span className="run-op">
                        <b>{title(r, s.user.personal)}</b>
                        {(r.orderId || r.quoteId) && <small> · {r.orderId || r.quoteId}</small>}
                        <code title={r.id}>{r.id}</code>
                        {r.recovered && (
                          <small className="recovered">已补记 · 业务已保存，耗时截至提交前</small>
                        )}
                      </span>
                      <span>
                        <RunStatus status={r.status} />
                        {r.code && <small>{r.code}</small>}
                      </span>
                      <span className="run-time">
                        <time dateTime={r.startedAt}>{timestamp.format(new Date(r.startedAt))}</time>
                        <small>{actor(r, s)}</small>
                      </span>
                      <span>{ms(r.durationMs)}</span>
                      <span aria-label={'模型 ' + r.modelCalls + ' 次，工具 ' + r.toolCalls + ' 次'}>
                        <span className="run-mobile">模型 / 工具 </span>
                        {r.modelCalls} / {r.toolCalls}
                      </span>
                      <span>
                        <span className="run-mobile">Token </span>
                        {tokens(r)}
                      </span>
                      <ChevronRight aria-hidden size={16} />
                    </button>
                  ))}
                </>
              ) : (
                <Nothing>
                  {active
                    ? '没有匹配的请求，请调整筛选条件。'
                    : '还没有请求轨迹。解析询价或运行离线评测后可在这里查看。'}
                </Nothing>
              )}
              <div className="paging">
                <span role="status">
                  共 {data.total} 条　{page} / {Math.max(1, Math.ceil(data.total / data.limit))} 页
                </span>
                <button className="btn" onClick={() => setPage(page - 1)} disabled={page <= 1}>
                  <ChevronLeft />
                  上一页
                </button>
                <button
                  className="btn"
                  onClick={() => setPage(page + 1)}
                  disabled={page * data.limit >= data.total}
                >
                  下一页
                  <ChevronRight />
                </button>
              </div>
            </>
          )}
        </section>
      )}
    </>
  )
}

// Preserve the timing tree and aggregate counters only. Future API fields,
// account identifiers, prices and business references stay in the workspace.
function exportTrace(r: Run) {
  const fields = [
    'id',
    'operation',
    'startedAt',
    'status',
    'durationMs',
    'code',
    'httpStatus',
    'promptVersion',
    'promptTokens',
    'completionTokens',
    'totalTokens',
    'usageReports',
    'modelCalls',
    'toolCalls',
    'toolErrors',
    'engine',
    'mode',
    'spans',
    'parentId',
    'kind',
    'name',
    'offsetMs',
    'round',
    'items',
    'usageReported',
  ]
  downloadBlob(
    new Blob([JSON.stringify(r, fields, 2)], { type: 'application/json' }),
    'trace-' + r.id + '.json'
  )
}

function RunDetail({ id, s, notify, related }: Context & { id: string; related: () => void }) {
  const valid = /^[a-f0-9]{32}$/.test(id)
  const { data: r, error, refresh } = useRead<Run>(valid ? 'traces/' + id : '')
  async function copy() {
    try {
      await navigator.clipboard.writeText(id)
      notify('已复制 Trace ID')
    } catch {
      notify('请选中 Trace ID 手动复制')
    }
  }
  return (
    <>
      <a className="link run-back" href="#logs">
        <ArrowLeft />
        返回运行记录
      </a>
      <div className="heading">
        <h1>轨迹详情</h1>
        {r && (
          <div className="actions">
            <button className="btn" onClick={copy}>
              <Copy />
              复制 Trace ID
            </button>
            <button
              className="btn"
              onClick={() => exportTrace(r)}
              title="仅导出技术指标与步骤，剔除账户、客户、报价和金额"
            >
              <Download />
              导出 JSON
            </button>
          </div>
        )}
      </div>
      {!valid || error ? (
        <div className="warning" role="alert">
          {error || 'Trace ID 格式无效。'}{' '}
          {valid && (
            <button className="link" onClick={refresh}>
              刷新
            </button>
          )}
        </div>
      ) : !r ? (
        <div role="status">
          <Nothing>正在读取轨迹…</Nothing>
        </div>
      ) : (
        <>
          <section className="panel pad run-detail" aria-label="请求摘要">
            <div className="actions">
              <h2>{title(r, s.user.personal)}</h2>
              <RunStatus status={r.status} />
              {!!r.httpStatus && <small>HTTP {r.httpStatus}</small>}
              {r.code && <Code code={r.code} />}
              <div className="grow" />
              <button className="link" onClick={related}>
                查看关联请求
                <ChevronRight />
              </button>
            </div>
            <p>
              Trace ID　<code>{r.id}</code>
            </p>
            {r.recovered && (
              <p className="recovered">
                已补记 · 业务已保存，耗时截至提交前{!r.httpStatus && '。中断时的 HTTP 结果未知。'}
              </p>
            )}
            {r.committed && (r.status === 'cancelled' || r.status === 'error') && (
              <p className="warning">本次操作已保存，请先核对业务记录，避免重复提交。</p>
            )}
            <dl>
              <div>
                <dt>开始时间（北京）</dt>
                <dd>
                  <time dateTime={r.startedAt}>{timestamp.format(new Date(r.startedAt))}</time>
                </dd>
              </div>
              <div>
                <dt>耗时</dt>
                <dd>{ms(r.durationMs)}</dd>
              </div>
              <div>
                <dt>模型 / 工具调用</dt>
                <dd>
                  {r.modelCalls} / {r.toolCalls} 次
                  {r.toolErrors > 0 && <small> · 工具异常 {r.toolErrors} 次</small>}
                </dd>
              </div>
              <div>
                <dt>Token 用量</dt>
                <dd>
                  {tokens(r)}
                  {!!r.usageReports && (
                    <small>
                      {' '}
                      · 输入 {r.promptTokens ?? 0} / 输出 {r.completionTokens ?? 0}
                    </small>
                  )}
                </dd>
              </div>
              <div>
                <dt>操作人</dt>
                <dd>
                  {actor(r, s)}
                  {r.actorId && actor(r, s) !== r.actorId && <small>{r.actorId}</small>}
                </dd>
              </div>
              {r.engine && (
                <div>
                  <dt>解析方式</dt>
                  <dd>
                    {r.engine === 'model' ? '模型解析' : r.engine === 'local' ? '本地规则' : r.engine}
                    {r.mode && ' · ' + (modes[r.mode] || r.mode)}
                  </dd>
                </div>
              )}
              {r.routing && (
                <div>
                  <dt>模型选择</dt>
                  <dd>
                    {r.routing === 'auto_local'
                      ? '自动 · 本地完成'
                      : r.routing === 'auto'
                        ? '自动 · 使用模型'
                        : r.routing === 'local'
                          ? '仅本地'
                          : '指定模型'}
                  </dd>
                </div>
              )}
              {r.provider && (
                <div>
                  <dt>模型配置</dt>
                  <dd>
                    {r.provider} · {r.model === 'custom' ? '自定义模型' : r.model} · {r.effort}
                  </dd>
                </div>
              )}
              {r.promptVersion && (
                <div>
                  <dt>提示词版本</dt>
                  <dd>{r.promptVersion}</dd>
                </div>
              )}
              {r.operation === 'catalog_import' && (
                <div>
                  <dt>导入商品</dt>
                  <dd>{r.itemCount} 项</dd>
                </div>
              )}
              {r.customerId && (
                <div>
                  <dt>客户 ID</dt>
                  <dd>{r.customerId}</dd>
                </div>
              )}
              {r.messageId && (
                <div>
                  <dt>消息</dt>
                  <dd>
                    <a className="link" href={'#inbox/' + r.messageId}>
                      {r.messageId}
                      <ChevronRight />
                    </a>
                  </dd>
                </div>
              )}
              {r.orderId && (
                <div>
                  <dt>订单</dt>
                  <dd>
                    <a className="link" href={'#orders/' + r.orderId}>
                      {r.orderId}
                      <ChevronRight />
                    </a>
                  </dd>
                </div>
              )}
              {r.quoteId && (
                <div>
                  <dt>报价</dt>
                  <dd>
                    <a className="link" href={'#quote/' + r.quoteId}>
                      {r.quoteId}
                      {r.version && ' · V' + r.version}
                      <ChevronRight />
                    </a>
                  </dd>
                </div>
              )}
              {(r.engine || r.operation === 'quote' || r.operation === 'order' || r.operation === 'export') &&
                r.status !== 'error' &&
                r.status !== 'cancelled' && (
                  <div>
                    <dt>报价明细</dt>
                    <dd>
                      {r.itemCount} 项 · {money(r.totalFen, true)}
                      <small>
                        {r.questionCount} 项待确认 · {r.warningCount} 项提醒
                      </small>
                    </dd>
                  </div>
                )}
              {r.parentTraceId && (
                <div>
                  <dt>来源轨迹</dt>
                  <dd>
                    <a href={'#logs/' + r.parentTraceId}>
                      <code>{r.parentTraceId}</code>
                    </a>
                  </dd>
                </div>
              )}
            </dl>
            {!!r.modelCalls && (
              <p>
                用量上报 {r.usageReports} / {r.modelCalls} 次。
                {r.usageReports < r.modelCalls && '未上报的请求不计入 Token 合计。'}未获取费用数据。
              </p>
            )}
            {r.operation === 'eval' && (
              <p>离线轨迹评测使用预设的模型响应。模拟调用不计入模型用量，也不产生外部模型费用。</p>
            )}
            <p>导出的 JSON 仅包含技术指标和步骤，已剔除账户、客户、报价编号及金额。</p>
          </section>
          {r.operation === 'compare' && r.comparison && (
            <div className="panel comparison">
              <ComparisonReport report={r.comparison} />
            </div>
          )}
          {r.operation === 'eval' && r.evaluation && (
            <>
              <section className="panel pad run-detail" aria-label="评测摘要">
                <div className="actions">
                  <h2>
                    业务回归　通过 {r.evaluation.passed} / {r.evaluation.total}
                  </h2>
                  <small>
                    评测集 <code>{r.evaluation.suite}</code>
                  </small>
                </div>
                {!!r.evaluation.failedCases?.length && (
                  <p>未通过的业务用例序号　{r.evaluation.failedCases.join('、')}</p>
                )}
              </section>
              <Trajectory report={r.evaluation.trajectory} />
            </>
          )}
          <section className="panel run-flow">
            <div className="paneltitle">
              <h2>
                执行步骤 <em>{r.spans?.length ?? 0}</em>
              </h2>
              <small>总耗时 {ms(r.durationMs)}</small>
            </div>
            {r.spans?.length ? (
              <Timeline spans={r.spans} duration={r.durationMs} />
            ) : (
              <Nothing>本次请求没有记录子步骤</Nothing>
            )}
          </section>
        </>
      )}
    </>
  )
}
const countedItems: Record<string, string> = {
  compare_live: '已运行用例',
  compare_scripted: '已运行用例',
  check_items: '提醒',
  compose_reply: '待确认',
  parse_local: '变更',
  build_context: '已有明细',
  chat: '请求工具',
}
function Timeline({ spans, duration }: { spans: Span[]; duration: number }) {
  const depths = new Map<string, number>()
  const percent = (value: number) => (100 * value) / (duration || 1) + '%'
  return (
    <ol>
      {spans.map((span) => {
        const depth = span.parentId ? (depths.get(span.parentId) ?? 0) + 1 : 0
        depths.set(span.id, depth)
        return (
          <li key={span.id} className="run-span" data-status={span.status}>
            <div style={{ paddingInlineStart: Math.min(depth, 4) * 12 }}>
              <b>{steps[span.name] || span.name}</b>
              {span.round && <small> · 第 {span.round} 轮</small>}
              <code>
                {span.kind}/{span.name}
              </code>
            </div>
            <div>
              <RunStatus status={span.status} />
              {span.code && <Code code={span.code} />}
            </div>
            <div>
              <div className="run-track" aria-hidden>
                <i style={{ left: percent(span.offsetMs), width: percent(span.durationMs) }} />
              </div>
              <small>
                开始 +{ms(span.offsetMs)}
                {span.httpStatus && ' · HTTP ' + span.httpStatus}
                {span.items !== undefined &&
                  ' · ' + (countedItems[span.name] || '结果') + ' ' + span.items + ' 项'}
                {span.kind === 'model' &&
                  (span.usageReported
                    ? ' · 输入 ' +
                      (span.promptTokens ?? 0) +
                      ' / 输出 ' +
                      (span.completionTokens ?? 0) +
                      ' Token'
                    : ' · 用量未上报')}
              </small>
            </div>
            <b>{ms(span.durationMs)}</b>
          </li>
        )
      })}
    </ol>
  )
}
