import { createRoot } from 'react-dom/client'
import { lazy, Suspense, useState, useEffect, useRef } from 'react'
import {
  LayoutDashboard,
  Inbox as InboxIcon,
  MessagesSquare,
  FileText,
  Sparkles,
  CalendarDays,
  Users,
  Package,
  Waypoints,
  Settings2,
  ChevronRight,
  PanelLeft,
  Search,
  Bell,
  CircleHelp,
  ArrowUpRight,
  Plus,
  ArrowRight,
  Clock3,
  Activity,
  Layers3,
  PackageCheck,
  Warehouse,
  WalletCards,
  Download,
  FlaskConical,
  ChevronDown,
  BookOpen,
} from 'lucide-react'
import type { Member, Quote, State } from './types'
import {
  api,
  roleLabels,
  canApprove,
  resetSession,
  customer,
  formatDate,
  money,
  nav,
  useQuoteLabels,
  bump,
  isOpen,
  StatusTag,
  Avatar,
  Modal,
  Trace,
  RunLink,
  downloadSheet,
  Nothing,
  Row,
} from './shared'
import type { Props } from './shared'
import Directory, { type CustomerView } from './Directory'
import Editor from './Editor'
import HomeComposer from './HomeComposer'
import type { InquiryLaunch } from './Inquiries'
import ModelSettings from './ModelSettings'
import Detail from './Detail'
import Orders from './Orders'
import Agenda, { AgendaPreview } from './Agenda'
import Receivables from './Receivables'
import Stock from './Stock'
import Board, { initialBoard } from './Board'

import Reminders, { ReminderBeacon } from './Reminders'
import Chats, { GuestPage } from './Chats'
import type { DraftBuffer } from './ChatDesk'

import './style.css'
import './quote.css'
import './workspace.css'
import { SessionGate, TeamSettings } from './Account'
import PersonalBackup from './PersonalBackup'
import './account.css'
import { DesktopBar } from './DesktopBar'

const Runs = lazy(() => import('./Runs'))
const Inbox = lazy(() => import('./Inbox'))
const Channels = lazy(() => import('./Channels'))
const Evaluation = lazy(() => import('./Evaluation'))

const menus = [
  { name: '工作台', key: 'home', icon: LayoutDashboard },
  { name: '会话工作台', key: 'chats', icon: MessagesSquare },
  { name: '消息中心', key: 'inbox', icon: InboxIcon },
  { name: '智能询价', key: 'new', icon: Sparkles },
  { name: '报价中心', key: 'quotes', icon: FileText },
  { name: '订单履约', key: 'orders', icon: PackageCheck },
  { name: '应收跟踪', key: 'receivables', icon: WalletCards },
  { name: '跟进日程', key: 'follow', icon: CalendarDays },
  { name: '商机看板', key: 'board', icon: Layers3 },
  { name: '客户管理', key: 'customers', icon: Users },
  { name: '商品中心', key: 'products', icon: Package },
  { name: '库存管理', key: 'stock', icon: Warehouse },
  { name: '运行记录', key: 'logs', icon: Activity },
  { name: '评测中心', key: 'eval', icon: FlaskConical },
  { name: '工作区设置', key: 'settings', icon: Settings2 },
]
function Actions() {
  return (
    <div className="actions">
      <button className="btn" onClick={() => nav('manual')}>
        <Plus />
        手动报价
      </button>
      <button className="btn primary" onClick={() => nav('new')}>
        <Sparkles />
        智能询价
      </button>
    </div>
  )
}
function App({ user }: { user: Member }) {
  const customerViewRef = useRef<CustomerView>({})
  const [quoteOrigin, setQuoteOrigin] = useState<{ id: string; customerId: string }>()
  const draftBuffers = useRef(new Map<string, DraftBuffer>())
  const [route, setRoute] = useState(location.hash.slice(1) || 'home')
  const [s, setState] = useState<State>()
  const [error, setError] = useState('')
  const [message, setMessage] = useState('')
  const timer = useRef(0)
  const [handoff, transfer] = useState<InquiryLaunch>()
  const [launch, nextLaunch] = useState(0)
  const latestReload = useRef(0)
  const [menu, setMenu] = useState(false)
  const [search, setSearch] = useState(false)
  const [term, setTerm] = useState('')
  const [board, setBoard] = useState(initialBoard)
  const [boardOrigin, setBoardOrigin] = useState('')
  const [page, arg, extra, originTab] = route.split('/')
  const current =
    page === 'chats'
      ? 'chats'
      : page === 'reminders'
        ? 'today'
        : page === 'channels'
          ? 'inbox'
          : page === 'quote' || page === 'manual'
            ? 'quotes'
            : page
  const [help, setHelp] = useState(false)
  const notify = (text: string) => {
    setMessage(text)
    clearTimeout(timer.current)
    timer.current = window.setTimeout(() => setMessage(''), 4500)
  }
  async function reload() {
    const sequence = ++latestReload.current
    try {
      const res = await api<State>('state')
      if (sequence !== latestReload.current) return
      if (res.user.id !== user.id) return resetSession()
      setState(res)
      setError('')
    } catch (e) {
      if (sequence === latestReload.current) setError((e as Error).message)
    }
  }
  useEffect(() => {
    reload()
    const hash = () => {
      setQuoteOrigin((v) => (v && location.hash === '#quote/' + v.id ? v : undefined))
      if (location.hash !== '#new/inquiry' && !location.hash.startsWith('#new/option/')) transfer(undefined)
      setBoardOrigin((id) => (location.hash === '#quote/' + id ? id : ''))
      setRoute(location.hash.slice(1) || 'home')
      setMenu(false)
      setSearch(false)
      window.scrollTo(0, 0)
    }
    const shortcut = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setSearch(true)
      }
    }
    const refresh = () => {
      if (document.visibilityState === 'visible') reload()
    }
    window.addEventListener('hashchange', hash)
    window.addEventListener('keydown', shortcut)
    document.addEventListener('visibilitychange', refresh)
    const id = window.setInterval(refresh, 60000)
    return () => {
      clearInterval(id)
      window.removeEventListener('hashchange', hash)
      window.removeEventListener('keydown', shortcut)
      document.removeEventListener('visibilitychange', refresh)
    }
  }, [])
  if (!s)
    return (
      <div className="empty">
        {error || '正在打开工作台…'}
        {error && (
          <button className="btn" onClick={reload}>
            重试
          </button>
        )}
      </div>
    )
  const pendingMessages = s.messages?.filter((m) => m.status === 'open').length || 0
  const awaiting = s.demo ? 0 : s.quotes.filter((q) => q.status === 'pending' && canApprove(s.user, q)).length
  const due = s.quotes.filter((q) => q.followUp && q.followUp <= s.today && isOpen(q))
  const selected = s.quotes.find((q) => q.id === arg)

  const props = { s, notify, reload }
  const found = s.quotes.filter((q) =>
    [q.title, q.id, customer(s, q.customerId), q.items.map((it) => it.name).join(' ')]
      .join(' ')
      .toLowerCase()
      .includes(term.trim().toLowerCase())
  )
  const title =
    page === 'reminders'
      ? '站内提醒'
      : page === 'today'
        ? '今日待办'
        : menus.find((m) => m.key === current)?.name
  const openQuote = (id: string) => nav('quote/' + id)
  const openInquiry = (value: InquiryLaunch) => {
    if (!value.res || value.restored) void reload()
    transfer(value)
    if (location.hash === '#new/inquiry') {
      nextLaunch((n) => n + 1)
      window.scrollTo(0, 0)
    }
    nav('new/inquiry')
  }
  return (
    <div className={'layout ' + (menu ? 'toggle' : '')}>
      <ReminderBeacon s={s} notify={notify} />
      <div className="shade" onClick={() => setMenu(false)} />
      <aside className="sidebar">
        <a href="#home" className="brand">
          <img width={33} src="/logo.svg" />
          QuoteFlow
        </a>
        <nav>
          {menus.map(({ key, name, icon: Icon }) => (
            <div key={key}>
              {key === 'home' && <h5>业务管理</h5>}
              {key === 'customers' && <h5>基础资料</h5>}
              {key === 'logs' && <h5>系统</h5>}
              <a className={key === current ? 'active' : ''} href={'#' + key} onClick={() => setMenu(false)}>
                <Icon />
                {name}
                {key === 'inbox' && pendingMessages > 0 && <b title="待回复">{pendingMessages}</b>}
                {key === 'follow' && due.length > 0 && <b>{due.length}</b>}
                {key === 'quotes' && awaiting > 0 && (
                  <b title={s.user.personal ? '待确认' : '待我审核'}>{awaiting}</b>
                )}
              </a>
            </div>
          ))}
        </nav>
        <div className="sidefoot">
          <button className="assist" onClick={() => setHelp(true)}>
            <CircleHelp />
            使用指南
            <ArrowUpRight />
          </button>
          <a href="#settings" className="profile">
            <span className="avatar">
              <Waypoints size={18} />
            </span>
            <div>
              <b>{s.user.personal ? s.user.name : s.user.teamName}</b>
              <small>
                {s.demo
                  ? '演示工作区'
                  : s.user.personal
                    ? '个人账号 · @' + s.user.username
                    : s.user.name + ' · ' + roleLabels[s.user.role]}
              </small>
            </div>
            <ChevronDown size={15} />
          </a>
        </div>
      </aside>
      <div className="workspace">
        <div className="top">
          <button className="icon" aria-label="切换导航" onClick={() => setMenu(!menu)}>
            <PanelLeft />
          </button>
          <span className="vline" />
          <a href="#home" className="crumb">
            工作空间
          </a>
          <ChevronRight className="crumb" size={14} />
          <strong>{title || '工作台'}</strong>
          <div className="grow" />
          <button
            className="quick"
            aria-label="搜索报价、客户"
            onClick={() => {
              setTerm('')
              setSearch(true)
            }}
          >
            <Search size={16} />
            <span>搜索报价、客户</span>
            <kbd>Ctrl K</kbd>
          </button>
          <a href="#today" aria-label="查看提醒" title="今日待办" className="icon bell">
            <Bell />
            {!!s.agenda?.length && <i />}
          </a>
          <a
            className="user"
            href="#settings"
            aria-label="账户与工作区设置"
            title={s.user.name + ' · 账户与工作区设置'}
          >
            {s.demo ? 'QF' : Array.from(s.user.name)[0]?.toUpperCase()}
          </a>
        </div>
        <main className={page === 'home' ? 'content homepage' : 'content'}>
          {error && (
            <div className="warning">
              {error}{' '}
              <button className="link" onClick={reload}>
                重试
              </button>
            </div>
          )}
          {(page === 'home' || !title) && (
            <>
              <HomeComposer {...props} open={openInquiry} />
              <AgendaPreview rows={s.agenda || []} />
              <div className="split">
                <div className="mincol">
                  <Quotes s={s} mini />
                </div>
                <Follow {...props} mini />
              </div>
            </>
          )}
          {page === 'quotes' && <Quotes key={route} s={s} initial={arg} />}
          {page === 'channels' && (
            <Suspense fallback={<p>正在载入渠道…</p>}>
              <Channels {...props} />
            </Suspense>
          )}
          {page === 'chats' && (
            <Chats
              {...props}
              id={arg}
              target={extra}
              fromMemory={originTab === 'memory' && !!extra}
              openReply={originTab === 'reply'}
              draftBuffers={draftBuffers.current}
              onChoose={(item) => {
                transfer(item)
                nav(item.choice ? 'new/option/' + item.res.draft.customerId : 'new/inquiry')
              }}
            />
          )}
          {page === 'inbox' && (
            <Suspense fallback={<p>正在载入消息…</p>}>
              <Inbox {...props} id={arg} open={openInquiry} />
            </Suspense>
          )}
          {page === 'stock' && <Stock {...props} id={arg} />}
          {page === 'receivables' && <Receivables key={route} {...props} id={arg} />}
          {page === 'reminders' && <Reminders {...props} key={arg} focus={arg} />}
          {page === 'today' && <Agenda key={route} {...props} id={arg} />}
          {page === 'orders' && <Orders key={route} {...props} id={arg} />}
          {page === 'follow' && <Follow {...props} />}
          {page === 'board' && (
            <Board s={s} view={board} change={setBoard} opened={setBoardOrigin}>
              <Actions />
            </Board>
          )}
          {(page === 'customers' || page === 'products') && (
            <Directory
              key={page}
              view={customerViewRef}
              customerId={page === 'customers' ? arg : undefined}
              openMemory={extra === 'memory'}
              page={page}
              data={s}
              onQuote={(id) => {
                const q = s.quotes.find((q) => q.id === id)
                if (q) setQuoteOrigin({ id, customerId: q.customerId })
                openQuote(id)
              }}
              onNew={(id) => nav('new/customer/' + id)}
              notify={notify}
              reload={reload}
            />
          )}
          {(page === 'new' || page === 'manual') && (
            <Editor
              key={route + '-' + launch}
              openInquiry={openInquiry}
              {...props}
              manual={page === 'manual'}
              handoff={
                arg === 'inquiry' || (arg === 'option' && handoff?.res?.draft.customerId === extra)
                  ? handoff
                  : undefined
              }
              original={selected}
              initCustomer={arg === 'customer' ? extra : undefined}
              returnTo={
                arg === 'customer'
                  ? 'customers/' + extra
                  : handoff?.res && handoff.deskRoom
                    ? 'chats/' + handoff.deskRoom
                    : undefined
              }
            />
          )}
          {page === 'quote' &&
            (selected ? (
              <Detail
                key={route + '-' + selected.revision}
                {...props}
                q={selected}
                fromBoard={boardOrigin === selected.id}
                fromCustomer={quoteOrigin?.id === selected.id ? quoteOrigin?.customerId : undefined}
                openInquiry={openInquiry}
              />
            ) : (
              <Nothing>找不到这份报价</Nothing>
            ))}
          {page === 'eval' && (
            <Suspense fallback={<p>正在载入评测中心…</p>}>
              <Evaluation />
            </Suspense>
          )}
          {page === 'logs' && (
            <Suspense fallback={<p>正在载入运行记录…</p>}>
              <Runs s={s} id={arg} notify={notify} business={<BusinessLogs s={s} />} />
            </Suspense>
          )}
          {page === 'settings' && (
            <>
              <div className="heading">
                <h1>工作区设置</h1>
              </div>
              <TeamSettings user={s.user} />
              <ModelSettings reload={reload} />
              {s.user.personal && s.storage === '本地文件' && <PersonalBackup reload={reload} />}
              <div className="panel pad settings">
                <h2>运行环境</h2>
                <dl>
                  <dt>应用版本</dt>
                  <dd>QuoteFlow 0.34.1 · 本地多账号版</dd>
                  <dt>工作区</dt>
                  <dd>
                    {s.demo
                      ? '青禾包装 · 含虚构示例数据'
                      : s.user.personal
                        ? s.user.name + ' · 个人工作区'
                        : s.user.teamName + ' · 团队工作区'}
                  </dd>
                  <dt>存储方式</dt>
                  <dd>{s.storage} · 上海时区 · 人民币</dd>
                  <dt>询价解析</dt>
                  <dd>{s.model || '本地规则模式 · 未连接外部模型'}</dd>
                </dl>
                <h2>数据与权限</h2>
                <p>
                  解析记录保存在当前工作区，生成建议不会自动发给客户。通过上方测试启用的模型仅供当前登录会话使用。
                </p>
                <p>
                  {s.model
                    ? '智能询价会将相关询价信息发送给配置的服务商。会话自动拟稿在本地完成，用模型核对网页来信前会单独确认。'
                    : '未配置模型时，消息由本地规则解析。也可按 README 使用环境变量配置其他兼容模型。'}
                </p>
                <div className="actions">
                  <a className="btn" onClick={downloadSheet} href="/api/catalog.xlsx">
                    <Download />
                    商品表
                  </a>
                  <a className="btn" onClick={downloadSheet} href="/api/inquiry.xlsx">
                    <Download />
                    询价模板
                  </a>
                  <button className="btn" onClick={() => setHelp(true)}>
                    <BookOpen />
                    使用指南
                  </button>
                </div>
              </div>
            </>
          )}
        </main>
      </div>
      {search && (
        <Modal title="搜索报价" close={() => setSearch(false)}>
          <input
            autoFocus
            className="field"
            value={term}
            onChange={(e) => setTerm(e.target.value)}
            placeholder="输入单号、客户、商品或报价名称"
          />
          <div className="findlist" onClick={() => setSearch(false)}>
            {found.map((q) => (
              <Row key={q.id} q={q} s={s} />
            ))}
            {!found.length && <Nothing>没有匹配的报价</Nothing>}
          </div>
        </Modal>
      )}
      {help && (
        <Modal title="使用指南" close={() => setHelp(false)}>
          <div className="guide">
            <b>1　准备资料</b>
            <p>从客户管理添加客户，在商品中心填写商品、阶梯价与交期，或导入 Excel。</p>
            <b>2　从客户消息生成报价</b>
            <p>
              在消息中心录入原话或导入 .eml
              邮件，核对客户后点「解析并核价」。若缺少规格可继续补充。先存回复草稿，再保存报价。外部回复后手工登记，系统不会代发。
            </p>
            <b>3　核价和交付</b>
            <p>
              {s.user.personal
                ? '保存草稿后核对金额、库存和交期，点「确认报价」后'
                : s.demo
                  ? '演示工作区允许同一人提交和确认报价。审核通过后'
                  : '核价后提交报价，由其他管理员或审核员审核。制单人和提交人均不能审核该版本。审核通过后'}
              可导出 Excel 或打印为 PDF。线下发给客户后，再标记已发送。
            </p>
            <b>4　客户改口时</b>
            <p>打开原报价，点击智能改单。询问假设价格会进入试算模式，原来的报价不变。</p>
            <b>5　转订单与收款</b>
            <p>
              在已报价或已成交的报价详情中转为订单，预占库存。线下核实到账后在订单履约中登记，到达约定金额后登记发货并扣减库存。未收款且未发货的订单可取消，原报价保持成交。
            </p>
            <b>6　查看商机进度</b>
            <p>
              商机看板以报价为单位，进行中的四列按跟进日期排序。点「已逾期」或「今日跟进」只看相应报价。客户要求暂停联系的事项请在「等客户联系」里回看。
            </p>
            <b>7　核对今天的工作</b>
            <p>
              在工作台点「今日待办」或右上方铃铛，按类型进入相关业务。可在库存管理核对流水、设置补货线，在应收跟踪分别设置定金日和尾款日。标记为仅内部核对的事项请勿主动催促。
            </p>
          </div>
          <button
            className="btn primary"
            onClick={() => {
              setHelp(false)
              nav('new')
            }}
          >
            开始询价
            <ArrowRight />
          </button>
        </Modal>
      )}
      {message && (
        <div className="toast" role="status">
          {message}
        </div>
      )}
    </div>
  )
}

function Quotes({ s, mini, initial }: { s: State; mini?: boolean; initial?: string }) {
  const labels = useQuoteLabels()
  const mine = s.user.personal ? '待确认' : '待我审核'
  const [term, setTerm] = useState(''),
    [status, setStatus] = useState(s.user.personal && initial === 'mine' ? 'pending' : initial || 'all')
  const [n, setN] = useState(0)
  const canReview = s.user.role === 'admin' || s.user.role === 'reviewer'
  const rows = s.quotes.filter(
    (q) =>
      (status === 'all' ||
        q.status === status ||
        (status === 'open' && isOpen(q)) ||
        (status === 'mine' && canReview && q.status === 'pending' && canApprove(s.user, q))) &&
      (q.id + q.title + customer(s, q.customerId)).toLowerCase().includes(term.toLowerCase().trim())
  )
  const set = (value: string) => {
    setStatus(value)
    setN(0)
  }
  const limit = mini ? 5 : 12
  return (
    <>
      {!mini && (
        <div className="heading">
          <h1>报价中心</h1>
          <Actions />
        </div>
      )}
      <section className="panel listpanel">
        {mini ? (
          <div className="paneltitle">
            <h2>最近报价</h2>
            <a className="link" href="#quotes">
              查看全部
              <ArrowRight />
            </a>
          </div>
        ) : (
          <div className="toolbar">
            <label className="search">
              <Search size={17} />
              <input
                placeholder="搜索单号、名称或客户"
                value={term}
                onChange={(e) => {
                  setTerm(e.target.value)
                  setN(0)
                }}
              />
            </label>
            <select
              className="field compact"
              aria-label="报价状态"
              value={status}
              onChange={(e) => set(e.target.value)}
            >
              <option value="all">全部状态</option>
              <option value="open">进行中</option>
              {canReview && !s.user.personal && <option value="mine">{mine}</option>}
              {Object.entries(labels)
                .filter(
                  ([v]) => v !== 'pending' || !s.user.personal || s.quotes.some((q) => q.status === 'pending')
                )
                .map(([v, l]) => (
                  <option key={v} value={v}>
                    {l}
                  </option>
                ))}
            </select>
          </div>
        )}
        {mini && (
          <div className="tabs">
            {[
              ['all', '全部'],
              s.user.personal ? ['draft', '草稿'] : canReview ? ['mine', mine] : ['pending', labels.pending],
              ['sent', '已报价'],
              ['won', '已成交'],
            ].map(([v, l]) => (
              <button key={v} onClick={() => set(v)} className={status === v ? 'chosen' : ''}>
                {l}
              </button>
            ))}
          </div>
        )}
        <div className="scroll">
          <table className="list">
            <thead>
              <tr>
                <th>报价名称 / 编号</th>
                <th>客户</th>
                <th>金额</th>
                <th>状态</th>
                {!mini && <th>下次跟进</th>}
                <th>报价日期</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {rows.slice(n * limit, (n + 1) * limit).map((q) => (
                <tr key={q.id} onClick={() => nav('quote/' + q.id)}>
                  <td>
                    <a href={'#quote/' + q.id}>
                      <b>{q.title}</b>
                      <small>
                        {q.id} · V{q.version}
                      </small>
                    </a>
                  </td>
                  <td>{customer(s, q.customerId)}</td>
                  <td className="amount">{money(q.total)}</td>
                  <td>
                    <StatusTag q={q} />
                  </td>
                  {!mini && (
                    <td>
                      {q.awaitCustomer && isOpen(q)
                        ? '等客户联系' + (q.followUp ? ' · ' + q.followUp : '')
                        : q.followUp || '—'}
                    </td>
                  )}
                  <td>{mini ? formatDate(q.date) : q.date}</td>
                  <td>
                    <ChevronRight size={15} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {rows.length === 0 && <Nothing>没有符合条件的报价</Nothing>}
        {!mini && (
          <div className="paging">
            <span>共 {rows.length} 份报价</span>
            <button className="btn" disabled={n === 0} onClick={() => setN(n - 1)}>
              上一页
            </button>
            <span>{n + 1}</span>
            <button className="btn" disabled={rows.length <= (n + 1) * limit} onClick={() => setN(n + 1)}>
              下一页
            </button>
          </div>
        )}
      </section>
    </>
  )
}

function Follow({ s, mini, reload, notify }: Props & { mini?: boolean }) {
  const [filter, setFilter] = useState(mini ? 'due' : 'all')
  const rows = s.quotes
    .filter(
      (q) =>
        isOpen(q) &&
        q.followUp &&
        (filter === 'all' || (filter === 'due' ? q.followUp <= s.today : q.followUp > s.today))
    )
    .sort((a, b) => a.followUp.localeCompare(b.followUp))
  const [item, setItem] = useState<Quote>()
  const [date, setDate] = useState('')
  async function apply() {
    try {
      await api('quotes', { action: 'followup', quote: { ...item, followUp: date } })
      setItem(undefined)
      await reload()
      notify(date ? '跟进日期已更新' : '跟进已完成')
    } catch (e) {
      setItem(undefined)
      notify((e as Error).message)
      await reload()
    }
  }
  return (
    <div className="mincol">
      {!mini && (
        <div className="heading">
          <h1>跟进日程</h1>
        </div>
      )}
      <section className="panel tasks">
        <div className="paneltitle">
          <h2>
            {mini ? '今日跟进' : '跟进任务'} <em>{rows.length}</em>
          </h2>
          {mini && (
            <a className="icon" href="#follow" aria-label="全部跟进">
              <ArrowUpRight />
            </a>
          )}
        </div>
        {!mini && (
          <div className="tabs">
            {[
              ['all', '全部'],
              ['due', '今天及逾期'],
              ['later', '即将到期'],
            ].map(([v, l]) => (
              <button key={v} onClick={() => setFilter(v)} className={filter === v ? 'chosen' : ''}>
                {l}
              </button>
            ))}
          </div>
        )}
        {rows.slice(0, mini ? 5 : undefined).map((q) => (
          <div key={q.id} className="task">
            <Avatar name={customer(s, q.customerId)} />
            <a href={'#quote/' + q.id}>
              <b>{customer(s, q.customerId)}</b>
              <small>{q.awaitCustomer ? '等客户联系 · 仅内部提醒' : q.title}</small>
            </a>
            {!mini && <StatusTag q={q} />}
            <button
              className={'due ' + (!q.awaitCustomer && q.followUp < s.today ? 'late' : '')}
              title="调整或完成跟进"
              onClick={() => {
                setItem(q)
                setDate(q.followUp)
              }}
            >
              <Clock3 size={13} />
              {q.followUp === s.today
                ? '今天'
                : q.followUp < s.today
                  ? (q.awaitCustomer ? '回看 ' : '逾期 ') + formatDate(q.followUp)
                  : q.followUp}
            </button>
          </div>
        ))}
        {!rows.length && <Nothing>暂无待跟进事项</Nothing>}
        {mini && (
          <a className="taskfoot" href="#follow">
            查看跟进日程
            <ArrowRight size={15} />
          </a>
        )}
      </section>

      {item && (
        <Modal title="调整跟进计划" close={() => setItem(undefined)}>
          <p>
            {customer(s, item.customerId)} · {item.title}
          </p>
          <label className="inline">
            <input
              type="checkbox"
              checked={!!item.awaitCustomer}
              onChange={(e) => setItem({ ...item, awaitCustomer: e.target.checked })}
            />
            等待客户主动联系，仅作内部提醒
          </label>
          <input
            type="date"
            aria-label="跟进日期"
            className="field"
            value={date}
            onChange={(e) => setDate(e.target.value)}
          />
          <div className="actions space">
            <button className="btn" onClick={() => setDate(bump(s.today, 1))}>
              明天
            </button>
            <button className="btn" onClick={() => setDate('')}>
              清除提醒
            </button>
            <button className="btn primary" onClick={apply}>
              {date ? '保存日期' : '确认完成'}
            </button>
          </div>
        </Modal>
      )}
    </div>
  )
}
function BusinessLogs({ s }: { s: State }) {
  const [only, set] = useState(false)
  return (
    <>
      <div className="heading">
        <p>包含客户原话和报价变更，仅供工作区内部核对。</p>
        <label className="inline">
          <input type="checkbox" checked={only} onChange={(e) => set(e.target.checked)} />
          只看询价解析
        </label>
      </div>
      <div className="panel logs">
        {s.logs
          .filter((e) => !only || e.engine)
          .map((e) => (
            <details key={e.id}>
              <summary>
                <span>{e.at.slice(0, 16).replace('T', ' ')}</span>
                <b>
                  {e.action}　{customer(s, e.customerId)}
                </b>
                <span>{e.engine === 'model' ? '模型解析' : e.engine ? '本地规则' : e.quoteId}</span>
                <ChevronDown size={16} />
              </summary>
              <div>
                {e.actorName && (
                  <p>
                    操作人　{e.actorName}
                    {!s.user.personal && e.actorRole && ' · ' + roleLabels[e.actorRole]}
                  </p>
                )}
                {e.message || '已记录状态变更'}
                <Trace steps={e.trace} />
                <RunLink id={e.traceId} />
                {e.orderId && (
                  <a className="link" href={'#orders/' + e.orderId}>
                    查看订单
                    <ArrowRight />
                  </a>
                )}
                {e.quoteId && (
                  <a className="link" href={'#quote/' + e.quoteId}>
                    查看当前报价
                    <ArrowRight />
                  </a>
                )}
              </div>
            </details>
          ))}
        {!s.logs.some((e) => !only || e.engine) && <Nothing>暂无相应的业务日志</Nothing>}
      </div>
    </>
  )
}
function RequestWarning() {
  const [notice, warn] = useState('')
  useEffect(() => {
    const show = (event: Event) => warn((event as CustomEvent<string>).detail)
    window.addEventListener('quoteflow:warning', show)
    return () => window.removeEventListener('quoteflow:warning', show)
  }, [])
  return notice ? (
    <div className="warning run-warning" role="alert">
      <span>{notice}</span>
      <button className="link" aria-label="关闭操作提示" onClick={() => warn('')}>
        关闭
      </button>
    </div>
  ) : null
}
createRoot(document.getElementById('root')!).render(
  location.pathname === '/chat' ? (
    <GuestPage />
  ) : (
    <>
      <DesktopBar />
      <RequestWarning />
      <SessionGate>{(user) => <App user={user} key={user.id} />}</SessionGate>
    </>
  )
)
