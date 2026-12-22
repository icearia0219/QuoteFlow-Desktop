import { useState } from 'react'
import { ReminderLink, SourceLink } from './Reminders'
import { ArrowRight, Check, ChevronRight, ListChecks, RefreshCw, Search, ArrowLeft } from 'lucide-react'
import type { Props } from './shared'
import { Nothing, useQuoteLabels } from './shared'
import './agenda.css'

const tasks = {
  message: ['待回复', 'inbox', '核对消息'],
  review: ['待审核', 'quote', '查看报价'],
  follow: ['待跟进', 'quote', '查看约定'],
  quiet: ['报价回看', 'quote', '查看报价'],
  collect: ['应收核对', 'receivables', '核对应收'],
  ship: ['待发货', 'orders', '查看订单'],
  restock: ['需补货', 'stock', '查看库存'],
}
type Kind = keyof typeof tasks
export type AgendaItem = {
  kind: Kind
  key: string
  title: string
  detail: string
  due?: string
  internal: boolean
  priority: number
  messageId?: string
  roomId?: string
}
function groups(rows: AgendaItem[]) {
  return (Object.keys(tasks) as Kind[])
    .map((kind) => ({ kind, count: rows.filter((r) => r.kind === kind).length }))
    .filter((g) => g.count > 0)
}
export function AgendaPreview({ rows }: { rows: AgendaItem[] }) {
  const labels = useQuoteLabels()
  if (!rows.length) return null
  return (
    <section className="qf-today-strip">
      <a href="#today" className="qf-today-title">
        <ListChecks size={18} />
        今日待办<strong>{rows.length}</strong>
      </a>
      <div>
        {groups(rows).map((g) => (
          <a key={g.kind} href={'#today/' + g.kind}>
            {g.kind === 'review' ? labels.pending : tasks[g.kind][0]} <b>{g.count}</b>
          </a>
        ))}
      </div>
      <a href="#today" className="link">
        查看全部
        <ArrowRight size={14} />
      </a>
    </section>
  )
}

export default function Agenda({ s, reload, id }: { id?: string } & Props) {
  const labels = useQuoteLabels()
  const [query, search] = useState('')
  const [refreshing, wait] = useState(false)
  const [page, go] = useState(0)
  const rows = s.agenda || []
  const scope = id && Object.hasOwn(tasks, id) ? id : ''
  const matched = rows.filter(
    (r) =>
      (!scope || r.kind === scope) &&
      [r.title, r.detail, r.key].join(' ').toLowerCase().includes(query.trim().toLowerCase())
  )
  const last = Math.max(0, Math.ceil(matched.length / 15) - 1)
  const active = Math.min(page, last)
  const contacts = matched.filter((r) => r.internal).length
  return (
    <div className="qf-agenda">
      <div className="heading">
        <div className="titleline">
          <a className="icon" href="#home" aria-label="返回工作台">
            <ArrowLeft />
          </a>
          <h1>今日待办</h1>
          <small>{s.today}</small>
        </div>
        <div className="actions">
          <ReminderLink s={s} />
          <label className="qf-today-search">
            <Search size={15} />
            <input
              type="search"
              aria-label="搜索待办"
              placeholder="搜索客户、商品或编号"
              value={query}
              onChange={(e) => {
                search(e.target.value)
                go(0)
              }}
            />
          </label>
          <button
            className="icon"
            aria-label="刷新待办"
            disabled={refreshing}
            onClick={async () => {
              wait(true)
              try {
                await reload()
              } finally {
                wait(false)
              }
            }}
          >
            <RefreshCw size={16} />
          </button>
        </div>
      </div>
      <nav className="qf-today-filters" aria-label="待办类别">
        <a href="#today" aria-current={!scope ? 'page' : undefined}>
          全部 {rows.length}
        </a>
        {groups(rows).map(({ kind, count }) => (
          <a key={kind} href={'#today/' + kind} aria-current={scope === kind ? 'page' : undefined}>
            {kind === 'review' ? labels.pending : tasks[kind][0]} {count}
          </a>
        ))}
      </nav>
      <div className="qf-today-note">
        <span>
          {scope === 'quiet'
            ? '报价发出至少 3 天、已到跟进日且暂未收到新来信。仅提示你回看进展。'
            : '按紧急程度和日期排序。完成对应业务后，待办自动更新。'}
        </span>
        {!!contacts && <span>{contacts} 项仅供内部核对</span>}
      </div>
      {!matched.length ? (
        <Nothing>
          {rows.length ? '没有符合条件的待办' : '当前没有待办'}{' '}
          {rows.length ? (
            <button
              className="link"
              onClick={() => {
                search('')
                location.hash = 'today'
              }}
            >
              清除筛选
            </button>
          ) : (
            <Check size={16} />
          )}
        </Nothing>
      ) : (
        <div className="qf-agenda-list">
          {matched.slice(active * 15, active * 15 + 15).map((r, i) => {
            const [kind, route, action] = tasks[r.kind]
            if (r.kind === 'quiet') {
              const quote = '#quote/' + encodeURIComponent(r.key)
              return (
                <article className="qf-agenda-row qf-quiet-row" key={'quiet' + r.key}>
                  <span className="qf-task-kind">{kind}</span>
                  <div>
                    <a href={quote}>
                      <strong>{r.title}</strong> · {r.key}
                    </a>
                    <p>{r.detail}</p>
                    <div className="qf-quiet-links">
                      <SourceLink row={r} />
                      <a className="link" href="#reminders/quiet">
                        管理提醒
                      </a>
                    </div>
                  </div>
                  <time dateTime={r.due}>{r.due === s.today ? '今天' : r.due}</time>
                  <a className="qf-task-action" href={quote}>
                    {action}
                    <ChevronRight size={15} />
                  </a>
                </article>
              )
            }
            return (
              <a
                key={r.kind + r.key + r.detail + i}
                href={'#' + route + '/' + encodeURIComponent(r.key)}
                className="qf-agenda-row"
              >
                <span className="qf-task-kind">{r.kind === 'review' ? labels.pending : kind}</span>
                <div>
                  <strong>{r.title}</strong> {r.internal && <small className="qf-internal">仅内部核对</small>}
                  <p>{r.detail}</p>
                </div>
                <time dateTime={r.due} className={r.due && r.due < s.today ? 'qf-late' : ''}>
                  {r.due === s.today ? '今天' : r.due || ''}
                </time>
                <span className="qf-task-action">
                  {action}
                  <ChevronRight size={15} />
                </span>
              </a>
            )
          })}
        </div>
      )}
      {last > 0 && (
        <div className="end">
          <button className="btn" disabled={!active} onClick={() => go(active - 1)}>
            上一页
          </button>
          <small>
            {active + 1} / {last + 1}
          </small>
          <button className="btn" disabled={active === last} onClick={() => go(active + 1)}>
            下一页
          </button>
        </div>
      )}
    </div>
  )
}
