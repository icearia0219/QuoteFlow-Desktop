import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import type { RefObject } from 'react'
import {
  ArrowLeft,
  ArrowUpRight,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Copy,
  Pencil,
  Plus,
  Search,
  X,
} from 'lucide-react'
import { useQuoteLabels, money, nav } from './shared'
import type { Customer, InboxMessage, Quote, State } from './types'
import { PreferencePanel } from './PreferencePanel'
import { ManualEntry } from './Inbox'
import './CustomerDirectory.css'

const tabs = ['概览', '报价记录', '客户记忆', '会话'] as const
type Tab = (typeof tabs)[number]

// The host keeps these UI coordinates in memory for this signed-in workspace only.
export type CustomerView = {
  search?: string
  filter?: string
  page?: number
  top?: number
  selected?: string
  tab?: Tab
  quote?: string
  detailTop?: number
}

type Props = {
  data: State
  customerId?: string
  openMemory?: boolean
  view?: RefObject<CustomerView>
  onQuote: (id: string) => void
  onNew: (customerId: string) => void
  onEdit: (customer?: Customer) => void
  reload: () => Promise<void>
  notify: (text: string) => void
}

const pageSize = 25
const amount = (fen: number) => money(fen, true)
const channelNames: Record<InboxMessage['channel'], string> = {
  web: '网页会话',
  wechat_lab: '微信模拟',
  wechat: '微信',
  wecom: '企业微信',
  phone: '电话',
  email: '邮件',
  other: '其他',
}

function matchContact(customer: Customer, query: string) {
  const contacts = [
    { name: customer.contact, phone: customer.phone, email: customer.email, role: '' },
    ...(customer.contacts || []),
  ]
  const match = (s?: string) => s?.toLowerCase().includes(query)
  const matched =
    query && contacts.find((c) => match(c.email) || match(c.phone) || match(c.name) || match(c.role))
  if (matched) {
    const field = match(matched.email) ? matched.email : match(matched.phone) ? matched.phone : matched.name
    return field || matched.role || ''
  }
  return !query || match(customer.name) || match(customer.note)
    ? customer.contact || customer.email || customer.phone || '未填写联系人'
    : null
}

export function CustomerDirectory({ customerId, view, ...props }: Props) {
  const { data, onNew, onEdit, onQuote } = props
  const local = useRef<CustomerView>({})
  const cache = view ?? local
  const [search, setSearch] = useState(cache.current.search ?? '')
  const [filter, setFilter] = useState(cache.current.filter ?? 'all')
  const [page, setPage] = useState(cache.current.page ?? 1)
  const list = useRef<HTMLDivElement>(null)
  const previous = useRef(customerId)
  const searchInput = useRef<HTMLInputElement>(null)
  const chosen = data.customers.find((c) => c.id === customerId)
  const query = search.trim().toLowerCase()
  const histories = new Map<string, Quote[]>()
  for (const q of data.quotes) {
    if (!histories.has(q.customerId)) histories.set(q.customerId, [])
    histories.get(q.customerId)!.push(q)
  }
  for (const qs of histories.values())
    qs.sort((a, b) => b.date.localeCompare(a.date) || b.id.localeCompare(a.id))
  const matches = data.customers.flatMap((c) => {
    if (filter !== 'all' && (filter === 'quoted') !== histories.has(c.id)) return []
    const match = matchContact(c, query)
    return match === null ? [] : [{ customer: c, match }]
  })
  const pages = Math.max(1, Math.ceil(matches.length / pageSize))
  const current = Math.min(page, pages)
  const rows = matches.slice((current - 1) * pageSize, current * pageSize)
  const split = !!customerId

  useLayoutEffect(() => {
    Object.assign(cache.current, { search, filter, page: current })
  }, [cache, search, filter, current])

  useLayoutEffect(() => {
    if (list.current) list.current.scrollTop = cache.current.top ?? 0
  }, [cache])

  useLayoutEffect(() => {
    const old = previous.current
    previous.current = customerId
    if (!customerId && old) {
      const button = list.current?.querySelector<HTMLButtonElement>(
        '[data-customer="' + CSS.escape(old) + '"]'
      )
      ;(button ?? searchInput.current)?.focus({ preventScroll: true })
    }
  }, [customerId])

  useEffect(() => {
    if (!customerId) return
    function escape(event: KeyboardEvent) {
      if (
        event.key === 'Escape' &&
        !event.defaultPrevented &&
        !event.isComposing &&
        !document.querySelector('dialog[open], [role="dialog"]')
      )
        nav('customers')
    }
    window.addEventListener('keydown', escape)
    return () => window.removeEventListener('keydown', escape)
  }, [customerId])

  function jump(index: number) {
    setPage(index)
    if (list.current) list.current.scrollTop = 0
  }
  function clear() {
    setSearch('')
    setFilter('all')
    jump(1)
  }
  function reveal() {
    clear()
    const idx = data.customers.findIndex((c) => c.id === customerId)
    jump(Math.floor(idx / pageSize) + 1)
    requestAnimationFrame(() =>
      list.current?.querySelector('[aria-current="true"]')?.scrollIntoView({ block: 'nearest' })
    )
  }

  return (
    <div className={'qfc-layout' + (split ? ' is-open' : '')}>
      <div className="qfc-directory">
        <div className="qfc-heading">
          <h1>客户管理</h1>
          <button className="qfc-create" onClick={() => onEdit()} aria-label="新增客户" title="新增客户">
            <Plus size={split ? 21 : 16} />
            <span>新增客户</span>
          </button>
        </div>
        <div className="qfc-tools">
          <div className="qfd-search">
            <Search size={16} />
            <input
              ref={searchInput}
              value={search}
              placeholder="搜索客户、电话或邮箱"
              aria-label="搜索客户"
              onChange={(event) => {
                setSearch(event.target.value)
                jump(1)
              }}
            />
            {!!search && (
              <button
                className="qfd-icon"
                aria-label="清除搜索"
                onClick={() => {
                  setSearch('')
                  jump(1)
                }}
              >
                <X size={14} />
              </button>
            )}
          </div>
          <select
            value={filter}
            aria-label="筛选客户"
            onChange={(event) => {
              setFilter(event.target.value)
              jump(1)
            }}
          >
            <option value="all">全部客户</option>
            <option value="quoted">有报价记录</option>
            <option value="new">暂无报价</option>
          </select>
          <span aria-live="polite" className="qfc-count">
            共 {matches.length} 条
          </span>
          <span className="qfc-latest">最近报价</span>
        </div>
        <div className="qfc-columns qfc-row">
          <span>客户名称</span>
          <span>联系人</span>
          <span>报价数</span>
          <span>最近报价</span>
          <span>操作</span>
        </div>
        <div
          className="qfc-rows"
          ref={list}
          onScroll={(event) => {
            cache.current.top = event.currentTarget.scrollTop
          }}
        >
          {rows.map(({ customer: c, match }) => {
            const quotes = histories.get(c.id) || []
            const recent = quotes[0]
            const contactDetail =
              query && match.toLowerCase().includes(query) && match !== c.contact ? match : c.email || c.phone
            const show = () => nav('customers/' + c.id)
            return (
              <div
                key={c.id}
                className={'qfc-entry qfc-row' + (c.id === customerId ? ' selected' : '')}
                onClick={show}
              >
                <button
                  className="qfc-name"
                  aria-label={c.name}
                  data-customer={c.id}
                  aria-current={c.id === customerId ? 'true' : undefined}
                >
                  <strong title={c.name}>{c.name}</strong>
                  <small title={match} className="qfc-secondary">
                    {match}
                  </small>
                  {c.note && (
                    <small className="qfc-note" title={c.note}>
                      {c.note}
                    </small>
                  )}
                </button>
                <div className="qfc-contact">
                  {c.contact || '—'}
                  {contactDetail && <small title={contactDetail}>{contactDetail}</small>}
                </div>
                <span className="qfc-qty">{quotes.length}</span>
                <div className="qfc-sum">
                  {recent ? (
                    <>
                      <span className="qfc-compact-sum">{amount(recent.total)}</span>
                      <button
                        className="qfc-amount"
                        onClick={(event) => {
                          event.stopPropagation()
                          onQuote(recent.id)
                        }}
                      >
                        <span>
                          {amount(recent.total)}
                          <small>{recent.date}</small>
                        </span>
                        <ArrowUpRight size={13} />
                      </button>
                    </>
                  ) : (
                    <span className="qfd-muted">暂无报价</span>
                  )}
                </div>
                <div className="qfc-actions" onClick={(event) => event.stopPropagation()}>
                  <button className="qfd-link" onClick={() => onNew(c.id)}>
                    新建报价
                  </button>
                  <button
                    className="qfd-icon"
                    title="编辑客户"
                    aria-label={'编辑客户 ' + c.name}
                    onClick={() => onEdit(c)}
                  >
                    <Pencil size={15} />
                  </button>
                </div>
              </div>
            )
          })}
          {!matches.length && (
            <div className="qfd-empty">
              {search || filter !== 'all' ? (
                <>
                  没有匹配的客户
                  <button className="qfd-link" onClick={clear}>
                    清除筛选
                  </button>
                </>
              ) : (
                <>
                  暂无客户记录
                  <button className="qfd-link" onClick={() => onEdit()}>
                    添加第一位客户
                  </button>
                </>
              )}
            </div>
          )}
        </div>
        {pages > 1 && (
          <div className="qfd-pagination">
            <span>共 {matches.length} 条</span>
            <button
              className="qfd-icon"
              disabled={current === 1}
              aria-label="上一页"
              onClick={() => jump(current - 1)}
            >
              <ChevronLeft size={16} />
            </button>
            <span aria-live="polite">
              {current} / {pages}
            </span>
            <button
              className="qfd-icon"
              disabled={current === pages}
              aria-label="下一页"
              onClick={() => jump(current + 1)}
            >
              <ChevronRight size={16} />
            </button>
          </div>
        )}
      </div>
      <div className="qfc-pane">
        {chosen ? (
          <Profile
            key={chosen.id}
            {...props}
            customer={chosen}
            quotes={histories.get(chosen.id) ?? []}
            cache={cache}
            reveal={rows.some((r) => r.customer.id === chosen.id) ? undefined : reveal}
          />
        ) : (
          customerId && (
            <div className="qfd-empty">
              客户不存在或已无权查看
              <button className="qfd-link" onClick={() => nav('customers')}>
                返回客户列表
              </button>
            </div>
          )
        )}
      </div>
    </div>
  )
}

type ProfileProps = Props & {
  customer: Customer
  quotes: Quote[]
  cache: RefObject<CustomerView>
  reveal?: () => void
}

function Profile({
  customer: c,
  openMemory,
  quotes,
  cache,
  data,
  onEdit,
  onNew,
  onQuote,
  reload,
  notify,
  reveal,
}: ProfileProps) {
  const labels = useQuoteLabels()
  const previous = cache.current.selected === c.id ? cache.current : {}
  const [tab, setTab] = useState<Tab>(openMemory ? '客户记忆' : (previous.tab ?? '概览'))
  const [expanded, setExpanded] = useState(previous.quote)
  const content = useRef<HTMLDivElement>(null)
  const title = useRef<HTMLHeadingElement>(null)
  const recent = quotes[0]
  function change(tab: Tab) {
    if (openMemory && tab !== '客户记忆') nav('customers/' + c.id)
    setTab(tab)
    if (content.current) content.current.scrollTop = 0
  }

  useLayoutEffect(() => {
    if (openMemory) setTab('客户记忆')
  }, [openMemory])

  useLayoutEffect(() => {
    const position = cache.current.selected === c.id ? (cache.current.detailTop ?? 0) : 0
    if (content.current) content.current.scrollTop = position
    cache.current.detailTop = position
    title.current?.focus({ preventScroll: true })
  }, [cache, c.id])

  useLayoutEffect(() => {
    Object.assign(cache.current, { selected: c.id, tab, quote: expanded })
  }, [cache, c.id, tab, expanded])

  function email(value?: string) {
    if (!value) return '未填写'
    return (
      <button
        className="qfc-email"
        title="复制邮箱"
        aria-label={'复制邮箱 ' + value}
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(value)
            notify('邮箱已复制')
          } catch {
            notify('无法访问剪贴板，请选中邮箱地址手动复制')
          }
        }}
      >
        <span>{value}</span>
        <Copy size={14} />
      </button>
    )
  }

  return (
    <section className="qfc-profile" aria-label="客户详情">
      <header>
        <div className="qfc-heading">
          <button className="qfd-icon qfc-back" aria-label="返回客户列表" onClick={() => nav('customers')}>
            <ArrowLeft size={18} />
          </button>
          <h2 ref={title} tabIndex={-1} title={c.name}>
            {c.name}
          </h2>
          <button className="qfd-link" onClick={() => onEdit(c)}>
            编辑资料
          </button>
          <ManualEntry s={data} reload={reload} customerId={c.id} />
          <button className="qfc-create" onClick={() => onNew(c.id)}>
            <Plus size={16} />
            新建报价
          </button>
          <button className="qfd-icon qfc-close" aria-label="关闭客户详情" onClick={() => nav('customers')}>
            <X size={19} />
          </button>
        </div>
        <dl className="qfc-info">
          <div>
            <dt>联系人</dt>
            <dd>{c.contact || '未填写'}</dd>
          </div>
          <div>
            <dt>电话</dt>
            <dd>{c.phone || '未填写'}</dd>
          </div>
          <div>
            <dt>邮箱</dt>
            <dd>{email(c.email)}</dd>
          </div>
        </dl>
        <div className="qfc-tabs" role="group" aria-label="切换客户详情">
          {tabs.map((t) => (
            <button key={t} aria-pressed={t === tab} onClick={() => change(t)}>
              {t}
              {t === '报价记录' && <span>{quotes.length}</span>}
            </button>
          ))}
        </div>
      </header>
      <div
        className="qfc-body"
        ref={content}
        onScroll={(e) => {
          cache.current.detailTop = e.currentTarget.scrollTop
        }}
      >
        {reveal && (
          <div className="qfc-excluded">
            所选客户不在当前列表中
            <button className="qfd-link" onClick={reveal}>
              定位到此客户
            </button>
          </div>
        )}
        {tab === '概览' && (
          <>
            {!!c.contacts?.length && (
              <details className="qfc-contacts">
                <summary>其他联系人（{c.contacts.length}）</summary>
                {c.contacts.map((p, i) => (
                  <div key={p.id || i}>
                    <span>
                      {p.name || '未填写姓名'}
                      {p.role && <small>{p.role}</small>}
                    </span>
                    <span>{p.phone || '未填写电话'}</span>
                    <span>{email(p.email)}</span>
                  </div>
                ))}
              </details>
            )}
            <section className="qfc-block">
              <div className="qfc-title">
                <h3>最近报价</h3>
                {recent && (
                  <button className="qfd-link" onClick={() => onQuote(recent.id)}>
                    查看报价
                    <ChevronRight size={15} />
                  </button>
                )}
              </div>
              {recent ? (
                <>
                  <QuoteTitle quote={recent} />
                  <Lines key={recent.id} quote={recent} preview />
                </>
              ) : (
                <p className="qfd-muted">这位客户还没有报价记录</p>
              )}
            </section>
            <section className="qfc-block">
              <div className="qfc-title">
                <h3>客户记忆</h3>
                <button className="qfd-link" onClick={() => change('客户记忆')}>
                  管理
                  <ChevronRight size={15} />
                </button>
              </div>
              <PreferencePanel customer={c} reload={reload} version={data.revision} compact />
            </section>
            <div className="qfc-memo">
              <span>客户备注</span>
              <p>{c.note || '暂无备注'}</p>
            </div>
          </>
        )}
        {tab === '报价记录' && (
          <section className="qfc-block">
            <h3>历史报价</h3>
            {!quotes.length && <p className="qfd-muted">这位客户还没有报价记录</p>}
            {quotes.map((q) => {
              const open = expanded === q.id
              return (
                <div className="qfc-history" key={q.id}>
                  <button
                    className="qfc-history-head"
                    aria-expanded={open}
                    onClick={() => setExpanded(open ? undefined : q.id)}
                  >
                    <QuoteTitle quote={q} />
                    <span>{amount(q.total)}</span>
                    {open ? <ChevronDown size={16} /> : <ChevronRight size={16} />}
                  </button>
                  {open && (
                    <div className="qfc-revisions">
                      <Lines quote={q} />
                      <button className="qfd-link" onClick={() => onQuote(q.id)}>
                        查看报价
                        <ArrowUpRight size={14} />
                      </button>
                      {data.history
                        ?.filter((old) => old.customerId === c.id && old.id === q.id)
                        .map((old) => (
                          <details key={old.version}>
                            <summary>
                              V{old.version} · {old.date} · {labels[old.status]} · {amount(old.total)}
                            </summary>
                            <Lines quote={old} />
                          </details>
                        ))}
                    </div>
                  )}
                </div>
              )
            })}
          </section>
        )}
        {tab === '客户记忆' && (
          <section className="qfc-block">
            <PreferencePanel customer={c} reload={reload} version={data.revision} messages={data.messages} />
          </section>
        )}
        {tab === '会话' && (
          <Conversations messages={(data.messages ?? []).filter((m) => m.customerId === c.id)} />
        )}
      </div>
    </section>
  )
}

function QuoteTitle({ quote: q }: { quote: Quote }) {
  const labels = useQuoteLabels()
  return (
    <span className="qfc-quote-title">
      <strong>{q.title || q.id}</strong>
      <span>
        {q.id} · V{q.version} · {labels[q.status]} · {q.date} · {q.items?.length ?? 0} 项
      </span>
    </span>
  )
}

function Lines({ quote: q, preview = false }: { quote: Quote; preview?: boolean }) {
  const [all, showAll] = useState(!preview)
  const rows = q.items || []
  const pending = q.questions?.length
  if (!rows.length) return <p className="qfd-muted">{pending ? '商品待确认' : '暂无商品明细'}</p>
  return (
    <>
      <table className="qfc-lines">
        <thead>
          <tr>
            <th>商品</th>
            <th>数量</th>
            <th>单价</th>
            <th>小计</th>
          </tr>
        </thead>
        <tbody>
          {(all ? rows : rows.slice(0, 3)).map((it) => (
            <tr key={it.productId}>
              <td title={it.sku}>{it.name}</td>
              <td>
                {it.qty.toLocaleString('zh-CN')} {it.unit}
              </td>
              <td>{amount(it.price)}</td>
              <td>{amount(it.qty * it.price)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <div className="qfc-total">
        {preview && rows.length > 3 && (
          <button className="qfd-link" onClick={() => showAll(!all)}>
            {all ? '收起明细' : '查看全部 ' + rows.length + ' 项'}
          </button>
        )}
        <span>{pending ? '待确认 · 暂估小计' : rows.length > 3 ? '整单合计' : '合计'}</span>
        <strong>{amount(q.total)}</strong>
      </div>
      {!!pending && <p className="qfd-muted">{q.questions.join('、')}</p>}
    </>
  )
}

function Conversations({ messages }: { messages: InboxMessage[] }) {
  return (
    <section className="qfc-block">
      <h3>关联消息</h3>
      {!messages.length && <p className="qfd-muted">这位客户还没有关联消息</p>}
      {messages.map((m) => {
        const link = m.roomId
          ? 'chats/' + m.roomId + '/' + m.id
          : m.channel === 'wechat_lab'
            ? 'chats/' + m.id
            : 'inbox/' + m.id
        return (
          <a key={m.id} className="qfc-conversation" href={'#' + link}>
            <div>
              <small>
                {channelNames[m.channel]} · {(m.sentAt || m.createdAt).slice(0, 16).replace('T', ' ')} ·{' '}
                {m.status === 'open' ? '待处理' : m.status === 'replied' ? '已回复' : '已归档'}
              </small>
              <p>{m.subject || m.text}</p>
            </div>
            <ChevronRight size={16} />
          </a>
        )
      })}
    </section>
  )
}
