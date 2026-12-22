import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import {
  ArrowLeft,
  Copy,
  MessageSquareText,
  Plus,
  Send,
  MoreHorizontal,
  PanelRight,
  X,
  Search,
} from 'lucide-react'
import { api, Modal, nav, type Props } from './shared'
import { ManualEntry } from './Inbox'
import type { Handoff } from './Inquiries'
import type { InboxMessage, Customer } from './types'
import {
  ContextPane,
  DeskComposer,
  labRooms,
  roomKey,
  captions,
  type Thread,
  type Board,
  type ChatRoom,
  type DraftBuffer,
} from './ChatDesk'
import './chats.css'
import './desk-list.css'

type Line = { at: string; reply: boolean; text: string; messageId?: string }
type Room = {
  id: string
  customerId: string
  owner?: string
  name?: string
  closed: boolean
  expires: number
  lease: number
  lines: Line[]
}
type Rooms = { rooms: Room[] | null; revision: number; now: number }
type Visit = { lines: Line[]; staff: boolean }
const stamp = (at: string) => at.slice(5, 16).replace('T', ' ')
const nonce = () => crypto.randomUUID()
async function visitor<T>(token: string, since: number, signal?: AbortSignal, payload?: unknown): Promise<T> {
  const res = await fetch('/api/visitor?since=' + since, {
    method: payload ? 'POST' : 'GET',
    credentials: 'omit',
    headers: { 'X-Chat-Invite': token, 'Content-Type': 'application/json' },
    body: payload ? JSON.stringify(payload) : undefined,
    signal,
  })
  const data = await res.json()
  if (!res.ok) throw Error(data.error || '聊天连接失败')
  return data
}
function useLive<T>(
  load: (since: number, signal: AbortSignal) => Promise<T>,
  revision: (d: T) => number,
  onChange?: () => void
) {
  const [data, set] = useState<T>()
  const [error, fail] = useState('')
  const [epoch, refresh] = useState(0)
  useEffect(() => {
    const ctrl = new AbortController()
    let timer = 0,
      last = -1
    async function next() {
      let wait = 100
      try {
        const d = await load(last, ctrl.signal)
        if (ctrl.signal.aborted) return
        if (last !== revision(d)) onChange?.()
        last = revision(d)
        set(d)
        fail('')
      } catch (e) {
        if (ctrl.signal.aborted) return
        fail((e as Error).message)
        wait = 8000
      }
      timer = window.setTimeout(next, wait)
    }
    void next()
    return () => {
      ctrl.abort()
      clearTimeout(timer)
    }
  }, [epoch])
  return { data, error, retry: () => refresh((n) => n + 1) }
}
function ChatFeed({
  lines,
  staff,
  select,
  contact,
  author,
  focus,
  pinned,
}: {
  lines: Line[]
  staff?: boolean
  select?: (id: string) => void
  contact?: string
  author?: (id?: string) => string
  focus?: string
  pinned?: boolean
}) {
  const area = useRef<HTMLDivElement>(null)
  const atBottom = useRef(true)
  const wasPinned = useRef(false)
  useLayoutEffect(() => {
    const feed = area.current
    if (!feed) return
    const selected = pinned && feed.querySelector<HTMLElement>('[aria-pressed=true]')
    if (selected) {
      // Only move this scroll container. A long message should show its beginning.
      const offset = selected.getBoundingClientRect().top - feed.getBoundingClientRect().top
      feed.scrollTop += offset - Math.max(8, (feed.clientHeight - selected.clientHeight) / 2)
    } else if (wasPinned.current || atBottom.current || !staff) {
      feed.scrollTop = feed.scrollHeight
    }
    wasPinned.current = !!pinned
  }, [pinned, focus, lines.length, staff])
  useLayoutEffect(() => {
    if (pinned || !area.current) return
    const feed = area.current
    const observer = new ResizeObserver(() => {
      if (atBottom.current) feed.scrollTop = feed.scrollHeight
    })
    observer.observe(feed)
    return () => observer.disconnect()
  }, [pinned])
  return (
    <div
      className="chat-feed"
      role="log"
      ref={area}
      onScroll={({ currentTarget: feed }) => {
        atBottom.current = feed.scrollHeight - feed.clientHeight - feed.scrollTop < 32
      }}
    >
      {!lines.length && (
        <p>{staff ? '等待客户发来消息' : '您好，您想了解什么商品？请告诉我们规格和数量。'}</p>
      )}
      {lines.map((l, i) => (
        <div key={i} className={!!staff === l.reply ? 'outgoing' : ''}>
          {(!staff ||
            !i ||
            (pinned && focus === l.messageId && !l.reply) ||
            lines[i - 1].reply !== l.reply ||
            stamp(lines[i - 1].at) !== stamp(l.at)) && (
            <small>
              {l.reply ? (staff ? author?.(l.messageId) || '销售' : '销售') : contact || '客户'}{' '}
              <time dateTime={l.at}>{pinned ? stamp(l.at) : stamp(l.at).slice(-5)}</time>
              {pinned && !l.reply && focus === l.messageId && <span className="desk-pin-tag">已定位</span>}
            </small>
          )}
          {staff && !l.reply && l.messageId ? (
            <button
              className="chat-bubble"
              data-message-id={l.messageId}
              title="在消息中心查看这条来信"
              aria-pressed={focus === l.messageId}
              onClick={() => select?.(l.messageId!)}
            >
              {l.text}
            </button>
          ) : (
            <div className="chat-bubble">{l.text}</div>
          )}
        </div>
      ))}
    </div>
  )
}
export function GuestPage({ invite }: { invite?: string }) {
  const token = invite || location.hash.slice(1)
  const { data, error, retry } = useLive<Visit>(
    (since, signal) => visitor(token, since, signal),
    (d) => d.lines.length
  )
  const [text, edit] = useState(''),
    [busy, work] = useState(false),
    [problem, fail] = useState('')
  const request = useRef('')
  async function send() {
    if (!text.trim() || busy) return
    work(true)
    fail('')
    try {
      request.current ||= nonce()
      await visitor(token, 0, undefined, { text, nonce: request.current })
      edit('')
      request.current = ''
    } catch (e) {
      fail((e as Error).message)
    } finally {
      work(false)
    }
  }
  return (
    <div className="chat-guest">
      <article className="chat-window">
        <header>
          <MessageSquareText size={21} />
          <div>
            <h2>在线询价</h2>
            <small>
              {error ? '连接暂停' : !data ? '连接中…' : data.staff ? '销售正在接待' : '可留言，销售稍后回复'}
            </small>
          </div>
        </header>
        <ChatFeed lines={error ? [] : data?.lines || []} />
        {(error || problem) && (
          <div className="warning" role="alert">
            {error || problem}{' '}
            {error && (
              <button className="link" onClick={retry}>
                重连
              </button>
            )}
          </div>
        )}
        <footer>
          <textarea
            className="field"
            aria-label="咨询内容"
            placeholder="输入商品、数量或其他问题…"
            value={text}
            disabled={busy || !!error}
            maxLength={3000}
            onChange={(e) => {
              edit(e.target.value)
              request.current = ''
            }}
          />
          <div className="actions">
            <small>请勿发送密码或支付信息</small>
            <button
              className="btn primary"
              disabled={busy || !data || !!error || !text.trim()}
              onClick={send}
            >
              <Send />
              发送消息
            </button>
          </div>
        </footer>
      </article>
    </div>
  )
}
const filters = ['全部', '未读', '待人工', '有草稿', '我接待'] as const
const reviewReasons: Record<string, string> = {
  select: '请选择关联报价',
  failed: '核价失败，请重试',
  human: '需要人工核对',
  review: '核对报价依据',
  paused: '辅助已暂停',
  stale: '报价依据已变更',
}
type Filter = (typeof filters)[number]
type Row = {
  room: ChatRoom
  customer?: Customer
  href: string
  summary: string
  status: string
  reason: string
  priority: number
  time: number
  matches: Record<Filter, boolean>
}

function listRow(
  room: ChatRoom,
  customer: Customer | undefined,
  history: InboxMessage[],
  thread: Thread | undefined,
  buffer: DraftBuffer | undefined,
  user: string,
  now: number,
  query: string
): Row | null {
  const last = room.lines.at(-1)
  const match = (text?: string) => text?.toLowerCase().includes(query)
  let summary = last?.text || '等待客户发来消息'
  let href = '#chats/' + room.id
  if (query && ![customer?.name, customer?.contact, customer?.email, customer?.phone].some(match)) {
    const line = room.lines
      .slice()
      .reverse()
      .find((line) => match(line.text))
    const record = history.find((m) => match(m.quoteId) || match(m.baseId))
    if (!line && !record && !match(thread?.selected)) return null
    const quote = match(thread?.selected)
      ? thread?.selected
      : match(record?.quoteId)
        ? record?.quoteId
        : record?.baseId
    summary = line?.text || quote + ' · ' + (record?.text || summary)
    const target = line ? !line.reply && line.messageId : record?.id
    if (target && target !== thread?.latest) href += '/' + target
  }
  const expired = !room.lab && room.expires <= now
  const hasDraft = !!(buffer?.value ?? thread?.draft.text)?.trim()
  const outdated =
    hasDraft &&
    !!thread &&
    ((buffer?.basis ?? thread.draft.basis) !== thread.basis ||
      (buffer && buffer.revision !== thread.draft.revision))
  const reason =
    thread?.pause ||
    thread?.draftIssue ||
    thread?.reason ||
    (outdated ? '原稿需要重新核对' : reviewReasons[thread?.status || ''] || '')
  const needsHelp = !room.closed && !!reason
  const status = room.closed
    ? '已结束'
    : expired
      ? '邀请过期'
      : needsHelp
        ? outdated || thread?.status === 'stale' || thread?.draftIssue || thread?.reason
          ? '待核对'
          : captions[thread?.status || ''] || '待人工'
        : hasDraft
          ? '有草稿'
          : thread?.status && thread.status !== 'done'
            ? captions[thread.status]
            : !last
              ? '待来信'
              : ''
  const open = history.filter((m) => m.status === 'open')
  const pending = open.length > 0 && !room.closed
  return {
    room,
    customer,
    href,
    summary,
    reason,
    status,
    priority: needsHelp ? 0 : pending ? 1 : 2,
    time: pending
      ? Math.min(...open.map((m) => Date.parse(m.createdAt)))
      : -(Date.parse(last?.at || '') || 0),
    matches: {
      全部: true,
      未读: !!thread?.unread,
      待人工: needsHelp,
      有草稿: hasDraft,
      我接待: !room.lab && !room.closed && room.owner === user && room.lease > now,
    },
  }
}

function Highlight({ text, query }: { text: string; query: string }) {
  const at = query ? text.toLowerCase().indexOf(query) : -1
  if (at < 0) return text
  const from = at > 15 ? at - 8 : 0
  return (
    <>
      {from > 0 ? '…' : ''}
      {text.slice(from, at)}
      <mark>{text.slice(at, at + query.length)}</mark>
      {text.slice(at + query.length)}
    </>
  )
}

function RoomIndex({
  matches,
  visible,
  filter,
  setFilter,
  query,
  search,
  selected,
  loading,
  empty,
  open,
  invalid,
}: {
  matches: Row[]
  visible: Row[]
  filter: Filter
  setFilter: (f: Filter) => void
  query: string
  search: (v: string) => void
  selected?: string
  loading: boolean
  empty: boolean
  open: () => void
  invalid: boolean
}) {
  const input = useRef<HTMLInputElement>(null)
  const list = useRef<HTMLDivElement>(null)
  const offsets = useRef(new Map<Filter, number>())
  const [order, hold] = useState<string[]>()
  const positions = new Map(order?.map((id, index) => [id, index]))
  const rows = order
    ? visible
        .slice()
        .sort((a, b) => (positions.get(a.room.id) ?? Infinity) - (positions.get(b.room.id) ?? Infinity))
    : visible
  const newRows = order ? visible.filter((row) => !positions.has(row.room.id)).length : 0
  const reset = () => {
    hold(undefined)
    if (list.current) list.current.scrollTop = 0
  }
  const changeSearch = (value: string) => {
    offsets.current.clear()
    reset()
    search(value)
  }
  const select = (f: Filter) => {
    offsets.current.set(filter, list.current?.scrollTop || 0)
    hold(undefined)
    setFilter(f)
  }
  useLayoutEffect(() => {
    if (list.current) list.current.scrollTop = offsets.current.get(filter) || 0
  }, [filter])
  const clear = () => {
    changeSearch('')
    setFilter('全部')
    input.current?.focus()
  }
  useEffect(() => {
    function key(event: KeyboardEvent) {
      if (
        event.defaultPrevented ||
        event.isComposing ||
        event.altKey ||
        event.metaKey ||
        event.ctrlKey ||
        event.shiftKey ||
        document.querySelector('dialog[open], [role="dialog"]') ||
        !list.current?.clientWidth
      )
        return
      const field = event.target as HTMLElement
      if (field === input.current && event.key === 'Escape') {
        changeSearch('')
        event.preventDefault()
        return
      }
      const fromSearch = field === input.current && (event.key === 'ArrowDown' || event.key === 'Enter')
      if (!fromSearch && field.closest('textarea, input, select, [contenteditable=true]')) return
      if (event.key === '/') {
        event.preventDefault()
        input.current?.focus()
        return
      }
      const links = Array.from(list.current.querySelectorAll('a'))
      if (!links.length) return
      const current = links.findIndex((a) => a.hasAttribute('aria-current'))
      const within = field.closest('.desk-list')
      const forward = event.key === 'j' || (within && event.key === 'ArrowDown')
      const backward = event.key === 'k' || (within && event.key === 'ArrowUp')
      if (!fromSearch && !forward && !backward) return
      const index = fromSearch
        ? 0
        : current < 0
          ? backward
            ? links.length - 1
            : 0
          : current + (forward ? 1 : -1)
      const next = links[index]
      if (!next) return
      event.preventDefault()
      next.focus({ preventScroll: true })
      next.scrollIntoView({ block: 'nearest' })
      next.click()
    }
    document.addEventListener('keydown', key)
    return () => document.removeEventListener('keydown', key)
  })
  const needle = query.trim().toLowerCase()
  return (
    <section className="desk-rooms" aria-label="会话列表">
      <div className="desk-search">
        <Search size={16} />
        <input
          ref={input}
          type="search"
          aria-label="搜索会话"
          aria-keyshortcuts="/"
          placeholder="客户、原话或关联单号"
          value={query}
          onChange={(e) => changeSearch(e.target.value)}
        />
        {!query && <kbd>/</kbd>}
      </div>
      <nav aria-label="筛选会话">
        {filters.map((f) => (
          <button key={f} aria-label={f} aria-pressed={filter === f} onClick={() => select(f)}>
            {f}
            <span>{matches.filter((row) => row.matches[f]).length}</span>
          </button>
        ))}
      </nav>
      {newRows > 0 && (
        <button className="desk-index-refresh" onClick={reset}>
          有 {newRows} 个新会话，回到顶部
        </button>
      )}
      {invalid && !loading && (
        <p role="status" className="desk-missing">
          会话不存在或已无权访问
        </p>
      )}
      <div
        className="desk-list"
        ref={list}
        onScroll={({ currentTarget }) => {
          if (currentTarget.scrollTop > 0 && !order) hold(rows.map((row) => row.room.id))
          if (currentTarget.scrollTop === 0 && order) hold(undefined)
        }}
      >
        {rows.map(({ room, customer: c, href, summary, reason, status, matches }) => {
          const last = room.lines.at(-1)
          return (
            <a
              key={room.id}
              aria-current={room.id === selected ? 'page' : undefined}
              href={href}
              onClick={open}
            >
              <div className="desk-line">
                {matches.未读 && <i className="desk-unread" aria-label="未读" role="img" />}
                <b>
                  <Highlight text={c?.contact || c?.name || '客户'} query={needle} />
                </b>
                {!!c?.contact && (
                  <small>
                    <Highlight text={c.name} query={needle} />
                  </small>
                )}
                {last && (
                  <time dateTime={last.at} title={stamp(last.at)}>
                    {stamp(last.at).slice(-5)}
                  </time>
                )}
              </div>
              <div className="desk-clip" title={summary}>
                <Highlight text={summary} query={needle} />
              </div>
              <div className="desk-between">
                <small>{room.lab ? '微信模拟' : '网页会话'}</small>
                {status && (
                  <small title={reason || status} className={matches.待人工 ? 'desk-warn' : 'desk-note'}>
                    {status}
                  </small>
                )}
              </div>
            </a>
          )
        })}
        {!rows.length && (
          <div className="desk-no-results">
            {loading ? '正在读取会话…' : empty ? '邀请一位客户开始会话' : '没有符合条件的会话'}
            {!loading && !empty && (
              <button className="link" onClick={clear}>
                清除筛选
              </button>
            )}
          </div>
        )}
      </div>
      {rows.length > 1 && (
        <small className="desk-shortcuts" aria-keyshortcuts="j k">
          <span>共 {rows.length} 个会话</span>
          <span>
            <kbd>J</kbd> <kbd>K</kbd> 切换会话
          </span>
        </small>
      )}
    </section>
  )
}

export default function Chats({
  s,
  reload,
  notify,
  id,
  target,
  fromMemory,
  openReply,
  onChoose,
  draftBuffers,
}: Props & {
  id?: string
  target?: string
  fromMemory?: boolean
  openReply?: boolean
  onChoose: (h: Handoff) => void
  draftBuffers: Map<string, DraftBuffer>
}) {
  const { data, error, retry } = useLive<Rooms>(
    (since, signal) => api<Rooms>('chats?since=' + since, undefined, undefined, signal),
    (d) => d.revision,
    () => void reload()
  )
  const [create, show] = useState(false),
    [contact, choose] = useState(s.customers[0]?.id || ''),
    [busy, work] = useState(false),
    [problem, fail] = useState('')
  const [link, invite] = useState<{ id: string; token: string }>(),
    [preview, view] = useState(false)
  const [board, update] = useState<Board>()
  const [deskError, setDeskError] = useState('')
  const [version, bump] = useState(0)
  const [filter, setFilter] = useState<Filter>('全部')
  const [query, search] = useState('')
  const [facts, details] = useState(false)
  const [list, setList] = useState(false)
  const buffers = useRef(draftBuffers)
  const request = useRef(0)
  const readByRoom = useRef(new Map<string, string>())
  const feedHost = useRef<HTMLElement>(null)
  const refresh = () => {
    request.current++
    bump((v) => v + 1)
    retry()
  }
  useEffect(() => {
    const controller = new AbortController()
    const serial = ++request.current
    api<Board>('workbench', undefined, undefined, controller.signal)
      .then((b) => {
        if (controller.signal.aborted || request.current !== serial) return
        // A GET initiated before the read receipt must not restore an unread marker.
        for (const [key, thread] of Object.entries(b.threads))
          if (readByRoom.current.get(key) === thread.latest) thread.unread = false
        update(b)
        setDeskError('')
      })
      .catch((e) => {
        if (!controller.signal.aborted && request.current === serial) setDeskError(e.message)
      })
    return () => controller.abort()
  }, [s.revision, data?.revision, version, id, target])

  const messages = s.messages || []
  const rooms: ChatRoom[] = [...(data?.rooms || []), ...labRooms(messages)]
  const now = data?.now || 0
  const byRoom = new Map<string, InboxMessage[]>()
  for (const message of messages) {
    if (message.channel !== 'web' && message.channel !== 'wechat_lab') continue
    const key = roomKey(message)
    if (!byRoom.has(key)) byRoom.set(key, [])
    byRoom.get(key)!.push(message)
  }
  const customers = new Map(s.customers.map((c) => [c.id, c]))
  const needle = query.trim().toLowerCase()
  const matches = rooms
    .flatMap((room) => {
      const row = listRow(
        room,
        customers.get(room.customerId),
        byRoom.get(room.id) || [],
        board?.threads[room.id],
        buffers.current.get(room.id),
        s.user.id,
        now,
        needle
      )
      return row ? [row] : []
    })
    .sort((a, b) => a.priority - b.priority || a.time - b.time || a.room.id.localeCompare(b.room.id))
  const visible = matches.filter((row) => row.matches[filter])

  const labID = messages.find((m) => m.id === id && m.channel === 'wechat_lab')
  const routeID = labID ? roomKey(labID) : id
  const [chosen, remember] = useState<string | null>(null)
  const selected = rooms.find((room) => room.id === (routeID ?? chosen))
  const invalid =
    (id !== undefined && !selected) ||
    (target !== undefined && (!id || !target || (!!labID && target !== labID.id)))
  const excluded = !!selected && !visible.some((row) => row.room.id === selected.id)
  const r =
    invalid || (!target && needle && !matches.some((row) => row.room === selected)) ? undefined : selected
  const t = r && board?.threads[r.id]
  const history = r ? (byRoom.get(r.id) || []).filter((m) => m.customerId === r.customerId) : []
  const available = history.filter((m) => m.status === 'open')
  const currentId = t?.latest || available[0]?.id
  // A link to the active simulator turn follows subsequent messages for this
  // visit only. Reopening the original link later pins it to the old turn.
  const [liveLab, follow] = useState<string>()
  useLayoutEffect(() => {
    follow(
      labID?.id && target === undefined && labID.id === available[0]?.id && labID.id === currentId
        ? labID.id
        : undefined
    )
  }, [id, target, labID?.id])
  const focused = target ?? (labID?.id === liveLab ? undefined : labID?.id)
  const badTarget = !!focused && !r?.lines.some((line) => !line.reply && line.messageId === focused)
  // Source links are read-only, including when the selected bubble happens
  // to be the newest. Only the inbox's explicit reply action can compose.
  const older = (!!target && !openReply) || (!!focused && currentId !== focused)
  // Only the desktop's single ongoing conversation can resume on first entry.
  // A stale or historical link must not become an implicit live reply target.
  useEffect(() => {
    if (!data || !board) return
    if (routeID !== undefined) {
      remember(selected && !invalid && !badTarget && !older ? routeID : '')
    } else if (chosen === null) {
      remember(
        window.quoteFlowDesktop && !query && filter === '全部' && rooms.length === 1 && rooms[0].lines.length
          ? rooms[0].id
          : ''
      )
    }
  }, [routeID, data, board, chosen, invalid, badTarget, older])
  const syncing = !!t && !!available.length && available[0].id !== t.latest
  const pick = !badTarget && !older ? available.find((m) => m.id === currentId) : undefined
  const expired = !!r && !r.lab && r.expires <= now
  const mine = !!r && (r.lab || (r.owner === s.user.id && r.lease > now))
  const currentCustomer = r && customers.get(r.customerId)
  const path = (room: ChatRoom) => 'chats/' + room.id

  const threadUpdate = (next: Thread) => {
    if (!r) return
    // Cancel a GET that was in flight when this write completed, then resync
    // other threads. A late write response cannot roll a newer thread back.
    request.current++
    update((prev) => {
      if (!prev) return prev
      const current = prev.threads[r.id]
      if (
        current &&
        (current.latest !== next.latest ||
          current.check !== t?.check ||
          current.draft.revision > next.draft.revision)
      )
        return prev
      return { ...prev, threads: { ...prev.threads, [r.id]: next } }
    })
    bump((v) => v + 1)
  }
  useEffect(() => {
    details(false)
    setList(false)
    fail('')
  }, [routeID, focused])
  const readable =
    t?.unread &&
    !badTarget &&
    !older &&
    !syncing &&
    !excluded &&
    !list &&
    !facts &&
    !preview &&
    !create &&
    !error &&
    !deskError
  useEffect(() => {
    const latest = t?.latest
    if (!r || !latest || !readable) return
    const bubble = feedHost.current?.querySelector('[data-message-id="' + CSS.escape(latest) + '"]')
    if (!bubble) return
    const key = r.id
    const ctrl = new AbortController()
    let visible = false,
      submitted = false,
      timer = 0
    const schedule = () => {
      window.clearTimeout(timer)
      if (submitted || !visible || document.visibilityState !== 'visible') return
      timer = window.setTimeout(() => {
        if (document.visibilityState !== 'visible' || document.querySelector('dialog[open], [role="dialog"]'))
          return
        submitted = true
        api<Thread>('workbench', { action: 'seen', messageId: latest }, undefined, ctrl.signal)
          .then(() => {
            if (ctrl.signal.aborted) return
            readByRoom.current.set(key, latest)
            update((b) =>
              b && b.threads[key]?.latest === latest
                ? { ...b, threads: { ...b.threads, [key]: { ...b.threads[key], unread: false } } }
                : b
            )
          })
          .catch(() => {
            submitted = false
          })
      }, 300)
    }
    const observer = new IntersectionObserver((entries) => {
      visible = entries[entries.length - 1].isIntersecting
      schedule()
    })
    observer.observe(bubble)
    document.addEventListener('visibilitychange', schedule)
    return () => {
      ctrl.abort()
      observer.disconnect()
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', schedule)
    }
  }, [t?.latest, readable, r?.id, r?.lines.length])
  async function control(action: string) {
    if (busy || (!r && action !== 'enable' && action !== 'disable')) return
    if (
      action === 'resume' &&
      t?.pause === '客户要求真人接待' &&
      !confirm('客户已同意恢复辅助？仅处理今后的消息。')
    )
      return
    if (action === 'disable' && !confirm('关闭整个工作区的新来信自动辅助？保留收件与人工回复。')) return
    work(true)
    fail('')
    try {
      await api('workbench', { action, messageId: t?.latest, check: t?.check, confirm: true })
      await reload()
      refresh()
    } catch (e) {
      fail((e as Error).message)
    } finally {
      work(false)
    }
  }
  const desktop = !!window.quoteFlowDesktop
  async function send(cmd: { action: string; id?: string; customerId?: string; confirm?: boolean }) {
    if (busy) return false
    const origin = location.hash
    document.querySelectorAll('.desk-more[open]').forEach((el) => el.removeAttribute('open'))
    work(true)
    fail('')
    try {
      const out = await api<{ id: string; token: string }>('chats', cmd)
      if (location.hash === origin) {
        if (out.token) invite(out)
        show(false)
        if (cmd.action === 'chat_new') {
          setFilter('全部')
          search('')
          nav('chats/' + out.id)
        }
      }
      await reload()
      retry()
      return true
    } catch (e) {
      if (location.hash === origin) fail((e as Error).message)
      retry()
      return false
    } finally {
      work(false)
    }
  }
  return (
    <div className="chat-page desk-page">
      <div className="desk-tools">
        <div className="titleline">
          <a href="#inbox" className="icon" aria-label="返回消息中心">
            <ArrowLeft />
          </a>
          <h1>会话工作台</h1>
        </div>
        <div className="actions">
          {board && (s.user.role === 'demo' || s.user.role === 'admin') && (
            <button
              disabled={busy}
              className="link"
              title={board.automatic ? '停用整个工作区的自动辅助' : '启用整个工作区的自动辅助'}
              onClick={() => control(board.automatic ? 'disable' : 'enable')}
            >
              工作区辅助 · {board.automatic ? '已开启' : '已关闭'}
            </button>
          )}
          <a className="btn" href="#inbox/mail">
            邮件往来
          </a>
          <ManualEntry s={s} reload={reload} />
          {s.demo && (
            <a className="btn" href="#channels/wechat-lab">
              微信模拟
            </a>
          )}
          {s.customers.length ? (
            <button
              className="btn"
              onClick={() => {
                fail('')
                show(true)
              }}
            >
              <Plus />
              邀请客户
            </button>
          ) : (
            <a href="#customers" className="btn">
              添加客户
            </a>
          )}
        </div>
      </div>
      {create && (
        <Modal title="邀请客户" close={() => show(false)}>
          <label>
            选择已有客户
            <select
              className="field"
              aria-label="会话客户"
              value={contact}
              onChange={(e) => choose(e.target.value)}
            >
              {s.customers.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </label>
          <p>
            {desktop
              ? '桌面端可在窗口内模拟客户。独立浏览器聊天请在网页版创建。'
              : '链接有效期 24 小时。持有者可以查看整段对话，请仅交给对应客户。'}
          </p>
          {problem && (
            <div role="alert" className="warning">
              {problem}
            </div>
          )}
          <button
            className="btn primary"
            disabled={busy || !contact}
            onClick={() => send({ action: 'chat_new', customerId: contact })}
          >
            创建会话
          </button>
        </Modal>
      )}
      {(error || (!create && problem)) && (
        <div className="warning" role="alert">
          {error || problem}{' '}
          <button
            className="link"
            onClick={() => {
              fail('')
              retry()
            }}
          >
            刷新
          </button>
        </div>
      )}

      {deskError && (
        <div className="warning">
          {deskError}{' '}
          <button className="link" onClick={refresh}>
            重新连接
          </button>
        </div>
      )}
      <div className={'desk-grid' + (list || !r ? ' show-list' : '') + (facts ? ' show-facts' : '')}>
        <RoomIndex
          matches={matches}
          visible={visible}
          search={search}
          query={query}
          filter={filter}
          setFilter={setFilter}
          empty={!rooms.length}
          loading={!data && !error}
          selected={r?.id}
          invalid={!!invalid}
          open={() => {
            fail('')
            setList(false)
            details(false)
          }}
        />
        {!r ? (
          <div className="desk-no-selection">
            <MessageSquareText size={25} strokeWidth={1.5} />
            {!data && !error
              ? '正在读取会话…'
              : invalid
                ? '请选择其他会话'
                : excluded
                  ? '当前会话不在搜索结果中'
                  : '选择一位客户开始接待'}
          </div>
        ) : (
          <>
            <article className="chat-window desk-dialog" ref={feedHost}>
              <header>
                <button className="icon desk-back" aria-label="返回会话列表" onClick={() => setList(true)}>
                  <ArrowLeft />
                </button>
                <div className="desk-who">
                  <h2>
                    {currentCustomer?.contact || currentCustomer?.name}{' '}
                    {currentCustomer?.contact && <small>· {currentCustomer.name}</small>}
                  </h2>
                  <small>
                    {r.lab
                      ? '微信模拟 · 仅本机'
                      : r.closed
                        ? '会话已结束'
                        : '网页会话 · ' +
                          (mine ? '由我接待' : r.owner && r.lease > now ? r.name + ' 接待中' : '待接管')}
                  </small>
                </div>
                <div className="actions">
                  {mine && t && !r.closed && !t.noContact && !badTarget && !older && board?.automatic && (
                    <button
                      className="link"
                      disabled={busy}
                      onClick={() => control(t.pause ? 'resume' : 'pause')}
                    >
                      {t.pause ? '恢复辅助' : '暂停辅助'}
                    </button>
                  )}
                  {!r.lab && !r.closed && !mine && !expired && !badTarget && !older && (
                    <button
                      className="btn primary"
                      disabled={busy || (r.lease > now && s.user.role !== 'admin' && !s.demo)}
                      onClick={() => send({ action: 'chat_take', id: r.id })}
                    >
                      {r.lease > now ? (s.demo ? '重新接管' : '管理员接管') : '接管会话'}
                    </button>
                  )}
                  <button
                    className="icon desk-open-facts"
                    aria-label="客户与报价依据"
                    onClick={() => details(true)}
                  >
                    <PanelRight />
                  </button>
                  {!r.lab && !r.closed && !older && !badTarget && (
                    <details className="desk-more">
                      <summary aria-label="会话操作">
                        <MoreHorizontal size={18} />
                      </summary>
                      <div>
                        {mine && (
                          <button disabled={busy} onClick={() => send({ action: 'chat_release', id: r.id })}>
                            释放接待
                          </button>
                        )}
                        <button
                          disabled={busy}
                          onClick={() =>
                            confirm('原链接将失效，确认重新邀请？') &&
                            send({ action: 'chat_renew', id: r.id })
                          }
                        >
                          重新邀请
                        </button>
                        <button
                          disabled={busy}
                          onClick={() =>
                            confirm('结束后客户链接失效，确认结束会话？') &&
                            send({ action: 'chat_close', id: r.id, confirm: true })
                          }
                        >
                          结束会话
                        </button>
                      </div>
                    </details>
                  )}
                </div>
              </header>
              {link?.id === r.id && !r.closed && !older && !badTarget && (
                <div className="chat-invite">
                  <small>{desktop ? '桌面端仅本机预览' : '链接 24 小时有效 · 本机地址仅限这台电脑'}</small>
                  <div className="actions">
                    {!desktop && (
                      <button
                        className="link"
                        onClick={async () => {
                          try {
                            await navigator.clipboard.writeText(location.origin + '/chat#' + link.token)
                            notify('已复制客户链接')
                          } catch {
                            fail('无法使用剪贴板，请在浏览器中打开客户页复制地址')
                          }
                        }}
                      >
                        <Copy />
                        复制客户链接
                      </button>
                    )}
                    {desktop ? (
                      <button className="link" onClick={() => view(true)}>
                        模拟客户
                      </button>
                    ) : (
                      <a
                        className="link"
                        target="_blank"
                        rel="noopener noreferrer"
                        href={'/chat#' + link.token}
                      >
                        打开客户页
                      </a>
                    )}
                  </div>
                </div>
              )}
              {preview && link?.id === r.id && (
                <Modal title="模拟客户" close={() => view(false)}>
                  <GuestPage invite={link.token} />
                </Modal>
              )}

              <ChatFeed
                key={'feed:' + r.id}
                lines={r.lines}
                staff
                focus={focused || pick?.id}
                pinned={!!focused}
                author={(id) => {
                  const name = messages.find((m) => m.id === id)?.repliedBy
                  return name === s.user.name ? '我' : name || '销售'
                }}
                select={(key) => nav('inbox/' + key)}
                contact={currentCustomer?.contact}
              />
              {badTarget ? (
                <footer role="status">
                  原消息不存在或已无权访问。
                  <a className="link" href={'#' + path(r)}>
                    查看当前会话
                  </a>
                </footer>
              ) : older ? (
                <footer role="status" className="desk-pin-note">
                  <span>{fromMemory ? '正在查看记忆来源 · 只读' : '正在查看历史消息，不能直接回复。'}</span>
                  {fromMemory && (
                    <a className="link" href={'#customers/' + r.customerId + '/memory'}>
                      返回客户记忆
                    </a>
                  )}
                  <a className="link" href={'#' + path(r)}>
                    查看最新消息
                  </a>
                </footer>
              ) : r.closed ? (
                <footer>本次会话已结束</footer>
              ) : expired ? (
                <footer>邀请已过期，请通过会话操作重新邀请。</footer>
              ) : !board ? (
                <footer>正在读取会话…</footer>
              ) : pick ? (
                <DeskComposer
                  key={'draft:' + r.id}
                  m={pick}
                  room={r}
                  mine={!!mine}
                  s={s}
                  reload={reload}
                  notify={notify}
                  thread={t}
                  automatic={board.automatic}
                  buffers={buffers.current}
                  onThread={threadUpdate}
                  refresh={refresh}
                  showFacts={() => details(true)}
                  offline={!!error || !!deskError || busy || syncing || !!(t && t.latest !== pick.id)}
                />
              ) : (
                <footer>{t?.noContact ? '客户要求停止联系' : '等待客户留言。'}</footer>
              )}
            </article>
            <div className="desk-inspector">
              <button
                aria-label="关闭客户与报价依据"
                className="desk-open-facts icon"
                onClick={() => details(false)}
              >
                <X />
              </button>
              <ContextPane
                key={r.id}
                s={s}
                room={r}
                reload={reload}
                thread={badTarget || older ? undefined : t}
                readOnly={badTarget || older}
                pinned={older && !badTarget ? focused : undefined}
                onChoose={onChoose}
                mine={!!mine}
                busy={busy || !!error || !!deskError || badTarget || older || syncing || expired || r.closed}
                refresh={refresh}
              />
            </div>
          </>
        )}
      </div>
    </div>
  )
}
