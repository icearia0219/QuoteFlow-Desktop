import type { ReactNode } from 'react'
import {
  ArrowUpDown,
  ArrowUpRight,
  CalendarDays,
  CalendarClock,
  CheckCircle2,
  ChevronDown,
  CircleDashed,
  Clock3,
  CircleAlert,
  Hourglass,
  History,
  Search,
  Send,
  X,
  SearchX,
  Layers3,
} from 'lucide-react'
import type { Quote, State } from './types'
import { labels, useQuoteLabels, isOpen, money, formatDate, bump } from './shared'
import './board.css'

type Scope = 'open' | 'won' | 'lost'
type Filter = 'today' | 'late' | 'waiting' | 'quiet'
type Sort = 'follow' | 'amount' | 'date'
type View = { scope: Scope; filter: Filter | ''; query: string; sort: Sort }
export const initialBoard: View = { scope: 'open', filter: '', query: '', sort: 'follow' }
const scopes = { open: '进行中', won: labels.won, lost: labels.lost }
const stages = { draft: CircleDashed, pending: Clock3, approved: CheckCircle2, sent: Send }
const filters = {
  late: { text: '已逾期', icon: CircleAlert },
  today: { text: '今日跟进', icon: CalendarClock },
  quiet: { text: '报价回看', icon: History },
  waiting: { text: '等客户联系', icon: Hourglass },
}
const sum = (rows: Quote[]) => money(rows.reduce((n, q) => n + q.total, 0))

// Due reminders can be internal because of another quote or order for the same customer.
// Use the agenda decision instead of inferring permission to contact from the date.
function timing(q: Quote, today: string, internal: Set<string>): Filter | '' {
  if (q.awaitCustomer || internal.has(q.id)) return 'waiting'
  if (!q.followUp || q.followUp > today) return ''
  return q.followUp < today ? 'late' : 'today'
}
function followText(q: Quote, today: string, when: Filter | '') {
  if (!isOpen(q)) return '创建于 ' + q.date
  if (when === 'quiet')
    return '待回看' + (q.sentAt ? ' · ' + formatDate(q.sentAt.slice(0, 10)) + ' 发出' : '')
  if (when === 'waiting') {
    if (!q.awaitCustomer) return '仅内部核对'
    return '等客户联系' + (q.followUp ? ' · ' + formatDate(q.followUp) + ' 回看' : '')
  }
  if (!q.followUp) return '未安排跟进'
  if (when === 'today') return '今天跟进'
  if (when === 'late') {
    const days = (Date.parse(today) - Date.parse(q.followUp)) / 86400000
    return '跟进逾期 ' + days + ' 天'
  }
  if (q.followUp === bump(today, 1)) return '明天跟进'
  return (q.followUp.slice(0, 4) === today.slice(0, 4) ? formatDate(q.followUp) : q.followUp) + ' 跟进'
}

type Props = {
  s: State
  view: View
  change: (next: View) => void
  opened: (id: string) => void
  children: ReactNode
}

export default function Board({ s, view, change, opened, children }: Props) {
  const labels = useQuoteLabels()
  const { scope, query, filter, sort } = view
  const active = scope === 'open'
  const showPending = !s.user.personal || s.quotes.some((q) => q.status === 'pending')
  const term = query.trim().toLowerCase()
  const names = new Map(s.customers.map((c) => [c.id, c.name]))
  const nameOf = (q: Quote) => names.get(q.customerId) || q.clientName || '未知客户'
  const internal = new Set(s.agenda?.filter((r) => r.kind === 'follow' && r.internal).map((r) => r.key))
  const quiet = new Set(s.agenda?.filter((r) => r.kind === 'quiet').map((r) => r.key))
  const when = (q: Quote) => {
    const status = timing(q, s.today, internal)
    if (status !== 'waiting' && s.user.personal && q.status === 'sent' && quiet.has(q.id)) return 'quiet'
    return status
  }
  const groups: Record<Scope, Quote[]> = { open: [], won: [], lost: [] }
  for (const q of s.quotes) {
    if (
      term &&
      ![q.id, nameOf(q), q.title, ...q.items.flatMap((it) => [it.name, it.sku])].some((text) =>
        text?.toLowerCase().includes(term)
      )
    )
      continue
    groups[q.status === 'won' || q.status === 'lost' ? q.status : 'open'].push(q)
  }
  const byDate = (a: Quote, b: Quote) =>
    b.date.localeCompare(a.date) || b.id.localeCompare(a.id, 'en', { numeric: true })
  const due = (q: Quote) => (when(q) === 'waiting' ? '2' : '1') + (q.followUp || '9999-12-31')
  const sorted = !active && sort === 'follow' ? 'date' : sort
  const shown = groups[scope].filter((q) => !filter || when(q) === filter)
  shown.sort((a, b) => {
    if (sorted === 'amount') return b.total - a.total || byDate(a, b)
    if (sorted === 'follow') return due(a).localeCompare(due(b)) || byDate(a, b)
    return byDate(a, b)
  })
  const filtered = Boolean(term || filter)
  const renderCard = (q: Quote) => {
    const name = nameOf(q)
    const status = active ? when(q) : ''
    const DateIcon = status ? filters[status].icon : CalendarDays
    return (
      <a
        href={'#quote/' + q.id}
        key={q.id}
        className="qfb-card"
        onClick={(e) => {
          if (!e.ctrlKey && !e.metaKey && !e.shiftKey && !e.altKey) opened(q.id)
        }}
      >
        <div className="qfb-client">
          <span aria-hidden="true" data-tint={name.charCodeAt(0) % 5}>
            {Array.from(name)[0]}
          </span>
          <strong title={name}>{name}</strong>
          <small>{q.id}</small>
        </div>
        <div className="qfb-subject" title={q.title}>
          {q.title}
        </div>
        <b>{money(q.total)}</b>
        <div className="qfb-foot">
          <span data-when={status} title={active && q.followUp ? '跟进日期 ' + q.followUp : undefined}>
            <DateIcon size={14} />
            {followText(q, s.today, status)}
          </span>
          <small>V{q.version}</small>
          <ArrowUpRight className="qfb-open" size={16} />
        </div>
      </a>
    )
  }
  return (
    <div className="qfb">
      <div className="heading">
        <h1>商机看板</h1>
        {children}
      </div>
      <div className="qfb-tools">
        <div className="qfb-tabs" role="group" aria-label="商机状态">
          {(Object.keys(scopes) as Scope[]).map((key) => (
            <button
              key={key}
              aria-label={scopes[key]}
              aria-pressed={scope === key}
              onClick={() => change({ ...view, scope: key, filter: '' })}
            >
              {scopes[key]}
              <span>{groups[key].length}</span>
            </button>
          ))}
        </div>
        <div className="qfb-fields">
          <label className="qfb-search">
            <Search size={15} />
            <input
              type="search"
              aria-label="搜索商机"
              placeholder="客户、商品或报价"
              value={query}
              onChange={(e) => change({ ...view, query: e.target.value })}
            />
          </label>
          <div className="qfb-sort">
            <ArrowUpDown size={14} />
            <select
              aria-label="商机排序"
              value={sorted}
              onChange={(e) => change({ ...view, sort: e.target.value as Sort })}
            >
              {active && <option value="follow">跟进优先</option>}
              <option value="amount">金额从高到低</option>
              <option value="date">最近创建</option>
            </select>
            <ChevronDown size={14} />
          </div>
        </div>
      </div>
      <div className="qfb-summary">
        <div className="qfb-total" aria-live="polite">
          {filtered ? '筛选金额' : active ? '在谈金额' : scope === 'won' ? '成交金额' : '未成交金额'}
          <strong data-board-total="">{sum(shown)}</strong>
          {filtered && <span>{shown.length} 份</span>}
        </div>
        {active && (
          <div className="qfb-quick" role="group" aria-label="跟进筛选">
            {(Object.keys(filters) as Filter[]).map((key) => {
              if (key === 'quiet' && !s.user.personal) return null
              const { text, icon: Icon } = filters[key]
              const count = groups.open.filter((q) => when(q) === key).length
              return (
                <button
                  key={key}
                  data-when={key}
                  aria-label={text}
                  aria-pressed={key === filter}
                  disabled={!count && filter !== key}
                  onClick={() => change({ ...view, filter: key === filter ? '' : key })}
                >
                  <Icon size={15} />
                  {text} <b>{count}</b>
                </button>
              )
            })}
          </div>
        )}
        {filtered && (
          <button className="qfb-clear" onClick={() => change({ ...view, filter: '', query: '' })}>
            <X size={14} />
            清除筛选
          </button>
        )}
      </div>
      {active && filter === 'quiet' && !!shown.length && (
        <div className="qfb-quiet-note">
          报价发出至少 3 天，暂未收到新来信。请先核对进展。
          <a className="link" href="#today/quiet">
            打开今日待办
          </a>
        </div>
      )}
      {!shown.length ? (
        <div className="qfb-empty" role="status">
          {filtered ? <SearchX size={27} /> : <Layers3 size={27} />}
          <h3>{filtered ? '当前分组没有匹配的商机' : '暂无' + scopes[scope] + '的商机'}</h3>
          <p>
            {filtered
              ? '可切换分组或清除筛选条件。'
              : active
                ? '保存一份新报价后，就能在这里跟进。'
                : '报价标记为“' + scopes[scope] + '”后会显示在这里。'}
          </p>
        </div>
      ) : active ? (
        <div className={showPending ? 'qfb-grid' : 'qfb-grid qfb-three'}>
          {(Object.keys(stages) as (keyof typeof stages)[])
            .filter((key) => showPending || key !== 'pending')
            .map((key) => {
              const list = shown.filter((q) => q.status === key)
              const Icon = stages[key]
              return (
                <section className="qfb-lane" key={key} data-stage={key} aria-label={labels[key]}>
                  <div className="qfb-stage">
                    <h2>
                      <Icon size={16} />
                      {labels[key]}
                      <span>{list.length}</span>
                    </h2>
                    <strong>{sum(list)}</strong>
                  </div>
                  {list.length ? list.map(renderCard) : <div className="qfb-noitems">暂无报价</div>}
                </section>
              )
            })}
        </div>
      ) : (
        <div className="qfb-grid" data-stage={scope}>
          {shown.map(renderCard)}
        </div>
      )}
    </div>
  )
}
