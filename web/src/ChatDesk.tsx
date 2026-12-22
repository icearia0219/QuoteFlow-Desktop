import { useState, useRef, useEffect } from 'react'
import { api, money, RunLink, type Props } from './shared'
import { PreferencePanel } from './PreferencePanel'
import { DeskChanges } from './DeskChanges'
import { QuoteOptions } from './QuoteOptions'
import { describe, type Session } from './ModelSettings'
import { useModelPicker, sameModel } from './ModelPicker'
import type { Handoff } from './Inquiries'
import type { InboxMessage, Quote, Result } from './types'
import './chat-desk.css'

type Personal = { text: string; for: string; revision: number; basis: string }
export type Thread = {
  latest: string
  status: string
  pause?: string
  noContact?: boolean
  check: string
  basis: string
  draft: Personal
  sources?: string[]
  result?: Result
  selected?: string
  reason?: string
  quoteToken?: string
  draftIssue?: string
  modelPreview?: { text: string }
  unread: boolean
}
export type Board = { threads: Record<string, Thread>; automatic: boolean }
export type ChatRoom = {
  id: string
  customerId: string
  owner?: string
  name?: string
  lease: number
  expires: number
  closed: boolean
  lab?: boolean
  lines: { at: string; reply: boolean; text: string; messageId?: string }[]
}
export const captions: Record<string, string> = {
  pending: '分析中',
  ready: '有建议',
  paused: '待人工',
  human: '待人工',
  manual: '待回复',
  review: '待核对',
  clarify: '需补问',
  stale: '已失效',
  failed: '分析失败',
  select: '待选报价',
  done: '已处理',
}
export function roomKey(m: InboxMessage) {
  return m.roomId || m.threadId || 'lab-' + m.customerId
}
export function labRooms(messages: InboxMessage[]) {
  const rooms = new Map<string, ChatRoom>()
  for (const m of messages) {
    if (m.channel !== 'wechat_lab') continue
    const key = roomKey(m)
    let room = rooms.get(key)
    if (!room) {
      room = {
        id: key,
        customerId: m.customerId,
        lab: true,
        closed: false,
        expires: Infinity,
        lease: 0,
        lines: [],
      }
      rooms.set(key, room)
    }
    room.lines.push({ at: m.createdAt, text: m.text, reply: false, messageId: m.id })
    if (m.delivery === 'simulated' && m.reply && m.repliedAt)
      room.lines.push({ at: m.repliedAt, text: m.reply, reply: true, messageId: m.id })
  }
  for (const room of rooms.values()) room.lines.sort((a, b) => Date.parse(a.at) - Date.parse(b.at))
  return Array.from(rooms.values())
}

export function ContextPane({
  s,
  room,
  reload,
  thread,
  onChoose,
  mine,
  busy,
  refresh,
  readOnly,
  pinned,
}: Pick<Props, 's' | 'reload'> & {
  readOnly?: boolean
  pinned?: string
  room: ChatRoom
  thread?: Thread
  onChoose: (item: Handoff) => void
  mine: boolean
  busy: boolean
  refresh: () => void
}) {
  const c = s.customers.find((x) => x.id === room.customerId)
  const result = thread?.result,
    rows = result?.draft.items || []
  const [opening, open] = useState(false)
  const [issue, setIssue] = useState('')
  const latest = useRef(thread?.latest)
  latest.current = thread?.latest
  const active = useRef(true)
  useEffect(() => {
    active.current = true
    return () => {
      active.current = false
    }
  }, [])
  useEffect(() => {
    setIssue('')
  }, [thread?.latest, thread?.quoteToken])
  const origin = s.messages?.find(
    (x) => x.id === (pinned || thread?.latest) && x.customerId === room.customerId && roomKey(x) === room.id
  )
  const linked =
    origin?.quoteId && s.quotes.find((q) => q.id === origin.quoteId && q.customerId === room.customerId)
  const canOpen = !!thread?.quoteToken && mine && !opening && !busy && !linked
  async function editQuote(option?: Quote) {
    if (!canOpen || !thread || !result || !origin) return
    const choice = option ? (result.comparison?.options.indexOf(option) ?? -1) + 1 : 0
    if (option && !choice) return
    const route = location.hash
    open(true)
    setIssue('')
    try {
      const input = { messageId: origin.id, token: thread.quoteToken, choice }
      let handoff: Handoff
      try {
        handoff = await api<Handoff>('workbench/quote', input)
      } catch (e) {
        if (!(e as Error).message.startsWith('已有其他解析')) throw e
        if (
          !active.current ||
          location.hash !== route ||
          !window.confirm('这条消息已有其他解析。用当前建议替换待续询价？已保存的报价不受影响。')
        )
          return
        handoff = await api<Handoff>('workbench/quote', { ...input, replace: true })
      }
      await reload()
      if (active.current && route === location.hash && latest.current === origin.id) onChoose(handoff)
    } catch (e) {
      if (active.current) {
        setIssue((e as Error).message)
        refresh()
      }
    } finally {
      if (active.current) open(false)
    }
  }
  if (!c) return null
  return (
    <aside className="desk-facts">
      {readOnly ? (
        <section>
          <h2>来信记录</h2>
          {origin ? (
            <>
              <dl>
                <dt>收到</dt>
                <dd>{origin.createdAt.slice(0, 16).replace('T', ' ')}</dd>
                <dt>状态</dt>
                <dd>
                  {origin.status === 'open' ? '待处理' : origin.status === 'replied' ? '已回复' : '已归档'}
                </dd>
                {origin.repliedAt && (
                  <>
                    <dt>回复</dt>
                    <dd>
                      {origin.repliedAt.slice(0, 16).replace('T', ' ')} {origin.repliedBy}
                    </dd>
                  </>
                )}
                {linked && (
                  <>
                    <dt>报价</dt>
                    <dd>
                      <a href={'#quote/' + linked.id}>
                        {linked.id} · 关联时 V{origin.version}
                      </a>
                    </dd>
                  </>
                )}
              </dl>
              <a href={'#inbox/' + origin.id}>查看消息详情 →</a>
              <RunLink id={origin.traceId} />
            </>
          ) : (
            <small>找不到对应的来信</small>
          )}
        </section>
      ) : (
        <section>
          <h2>{result?.comparison ? '方案对比' : '报价依据'}</h2>
          {result?.comparison ? (
            <QuoteOptions
              comparison={result.comparison}
              onChoose={linked ? undefined : editQuote}
              disabled={!canOpen}
            />
          ) : rows.length ? (
            <div className="desk-items">
              {rows.map((item) => (
                <div key={item.productId}>
                  <b>{item.name}</b> <small>{item.sku}</small>
                  <div className="desk-price">
                    <span>
                      {item.qty} {item.unit} × {money(item.price, true)}
                    </span>
                    <b>{money(item.price * item.qty, true)}</b>
                  </div>
                  {item.evidence && <small>{item.evidence}</small>}
                </div>
              ))}
              <div className="desk-price">
                <b>
                  {result?.draft.questions?.length || result?.draft.warnings?.length
                    ? '已识别商品暂估'
                    : '合计'}
                </b>
                <strong>{money(result!.draft.total, true)}</strong>
              </div>
            </div>
          ) : (
            <small>
              {thread?.status === 'pending' ? '正在核对商品和数量…' : '有明确商品及数量后展示价格'}
            </small>
          )}
          {[...(result?.draft.questions || []), ...(result?.draft.warnings || [])].map((q, i) => (
            <p key={i} className="desk-warn">
              {q}
            </p>
          ))}
          {result?.priceLookups?.map((x) => (
            <div key={x.sku}>
              <p>
                {x.date} · {x.sku}{' '}
                {x.status === 'matched' ? '历史价' : x.status === 'missing' ? '查无同日报价' : '价格冲突'}
              </p>
              {x.sources?.map((row) => (
                <a key={row.id + ':' + row.version} href={'#quote/' + row.id}>
                  {row.id} · V{row.version} · {row.date} {money(row.price, true)}
                  <br />
                </a>
              ))}
            </div>
          ))}
          {result?.draft.followUp && (
            <p className="desk-follow">
              {result.draft.awaitCustomer ? '等客户联系' : '建议跟进'} · {result.draft.followUp}
            </p>
          )}
          {linked ? (
            <a className="desk-quote-action" href={'#quote/' + linked.id}>
              查看报价 {linked.id} · V{linked.version}
            </a>
          ) : (
            thread?.quoteToken &&
            !result?.comparison && (
              <button className="desk-quote-action" disabled={!canOpen} onClick={() => void editQuote()}>
                {opening
                  ? '正在核对…'
                  : !mine
                    ? '接管后可建稿'
                    : result?.draft.id
                      ? '核对修订 · ' + result.draft.id
                      : result?.draft.questions?.length
                        ? '补齐报价明细'
                        : '核对并建报价'}
              </button>
            )
          )}
          {issue && (
            <p className="desk-warn" role="alert">
              {issue}
            </p>
          )}
          {result?.traceId && <RunLink id={result.traceId} newTab />}
        </section>
      )}
      <DeskChanges s={s} room={room} thread={thread} />
      <section>
        <div className="desk-between">
          <h2>客户记忆</h2>
          <a href={'#customers/' + c.id + '/memory'}>管理</a>
        </div>
        <PreferencePanel
          customer={c}
          compact
          readOnly={readOnly}
          pinned={pinned}
          reload={reload}
          version={s.revision}
          onChange={refresh}
        />
      </section>
      <section>
        <h2>客户资料</h2>
        <dl>
          <dt>客户</dt>
          <dd>{c.name}</dd>
          <dt>联系人</dt>
          <dd>{c.contact || '未填写'}</dd>
          {c.phone && (
            <>
              <dt>电话</dt>
              <dd>{c.phone}</dd>
            </>
          )}
          {c.email && (
            <>
              <dt>邮箱</dt>
              <dd>{c.email}</dd>
            </>
          )}
        </dl>
        {c.note && <p>{c.note}</p>}
        <a href={'#customers/' + c.id}>查看客户详情 →</a>
      </section>
    </aside>
  )
}
export type DraftBuffer = { value: string; basis: string; revision: number; edited: boolean }
type DeskComposerProps = Props & {
  m: InboxMessage
  room: ChatRoom
  thread?: Thread
  mine: boolean
  offline: boolean
  automatic: boolean
  refresh: () => void
  buffers: Map<string, DraftBuffer>
  onThread: (t: Thread) => void
  showFacts: () => void
}
export function DeskComposer({
  m,
  room,
  thread: t,
  mine,
  s,
  reload,
  notify,
  refresh,
  buffers,
  offline,
  automatic,
  onThread,
  showFacts,
}: DeskComposerProps) {
  const lab = !!room.lab
  const key = room.id
  const customer = s.customers.find((c) => c.id === m.customerId)
  const basis = t?.basis || m.id
  const rev = t?.draft.revision || 0
  const check = t?.check || ''
  const [local, setLocal] = useState<DraftBuffer | undefined>(buffers.get(key))
  const [busy, work] = useState(false)
  const [problem, fail] = useState('')
  const [approval, confirm] = useState('')
  const [compare, toggle] = useState(false)
  const [checkingModel, setCheckingModel] = useState(false)

  const [saving, persist] = useState(false)

  const previous = useRef<string>('')
  const editor = useRef<HTMLTextAreaElement>(null)
  const active = useRef(true)
  const inFlight = useRef(false)
  const request = useRef('')
  const data = t?.draft.text || (t?.draft.for === m.id ? '' : m.reply || '')
  const value = local?.value ?? data
  const serverConflict = !!local && local.revision !== rev && !saving
  const staleText = !!value && (local ? local.basis !== basis : !!t?.draft.text && t.draft.basis !== basis)
  const stale = serverConflict || staleText
  const draftIssue = !local?.edited && !stale && value.trim() === t?.draft.text && t?.draftIssue
  const ready = !!mine && !busy && !offline && !t?.noContact && !room.closed
  const previewKey = JSON.stringify([check, m.id, m.revision, value, room.owner, room.lease])
  const allowed =
    !!value.trim() &&
    ready &&
    !stale &&
    !draftIssue &&
    t?.status !== 'stale' &&
    (!lab || m.reply === value.trim())
  const approved = approval === previewKey && allowed
  const suggestion = t?.result?.reply
  const busyOrOld = offline || busy || !mine
  const flush = useRef<() => void>(() => {})
  // Keep buffers in App, scoped to this logged-in account. On a quick route
  // change, flush an eligible draft even before the debounce period expires.
  flush.current = () => {
    if (active.current && !problem && !approval && !busy && buffers.get(key) === local) void save()
  }
  useEffect(() => {
    active.current = true
    return () => {
      flush.current()
      active.current = false
    }
  }, [])
  useEffect(() => {
    if (!local || saving || rev <= local.revision) return
    // The save may have completed in the previous instance of this editor
    // after we switched back. Only reconcile identical text and basis.
    if (local.value.trim() === t?.draft.text && local.basis === t?.draft.basis && t.draft.for === m.id) {
      if (buffers.get(key) === local) buffers.delete(key)
      setLocal(undefined)
      fail('')
    }
  }, [local, rev, saving, t?.draft.text, t?.draft.basis, m.id])
  useEffect(() => {
    confirm('')
    toggle(false)
    request.current = ''
  }, [m.id, check, m.revision])
  function write(text: string, changedBasis = false) {
    const next = {
      value: text,
      basis: changedBasis ? basis : local?.basis || (t?.draft.text ? t.draft.basis : basis),
      revision: local?.revision ?? rev,
      edited: true,
    }
    buffers.set(key, next)
    setLocal(next)
    confirm('')
    fail('')
    request.current = ''
  }
  function accept() {
    if (!suggestion) return
    if (value && value.trim() !== suggestion.trim() && !compare) {
      toggle(true)
      return
    }
    previous.current = value
    write(suggestion, true)
    toggle(false)
    editor.current?.focus()
  }
  async function command(action: string, extra: object = {}) {
    return await api<Thread>('workbench', { action, messageId: m.id, check, ...extra })
  }
  async function action(cmd: string, extra: object = {}) {
    work(true)
    fail('')
    try {
      const next = await command(cmd, extra)
      if (active.current) onThread(next)
      refresh()
    } catch (e) {
      fail((e as Error).message)
      refresh()
    } finally {
      work(false)
    }
  }
  const { route, selector } = useModelPicker(s, reload, undefined, {
    room: key,
    busy: busy || saving || !!approval,
  })
  const canCheckModel =
    !lab && !!s.model && route?.mode !== 'local' && !!t?.modelPreview?.text && mine && automatic && !t.pause
  const modelLocked = !ready || saving || !!local?.edited || stale || !!approval || !!problem
  async function checkModel() {
    if (!canCheckModel || !t?.modelPreview || modelLocked || inFlight.current) return
    work(true)
    setCheckingModel(true)
    try {
      const session = await api<Session>('deepseek')
      if (!active.current) return
      const selection = session.selection
      if (
        !session.active ||
        !selection ||
        selection.model !== s.model ||
        session.checking ||
        (route?.base && !sameModel(route.base, selection))
      )
        throw new Error('请先在工作区设置中确认当前登录的模型连接，再重试。')
      const override = route?.target
      const service = describe(session.providers || [], override || selection)
      if (
        !window.confirm(
          '用 ' +
            service +
            ' 核对这条询价？\n\n' +
            t.modelPreview.text +
            '\n\n还会按需提供匹配商品的名称、货号、别名和单位。请检查有无敏感信息。服务商可能收取 API 费用。\n本次仅核对建议，保留个人草稿，不会发给客户。'
        )
      )
        return
      const next = await api<{
        thread: Thread
        outcome: 'model' | 'fallback'
        message: string
        traceId: string
      }>('workbench/model', {
        messageId: m.id,
        check: t.check,
        confirm: true,
        selection,
        override,
      })
      if (active.current) {
        toggle(false)
        onThread(next.thread)
        notify(next.message)
      }
      refresh()
    } catch (e) {
      if (active.current) fail((e as Error).message)
      refresh()
    } finally {
      work(false)
      setCheckingModel(false)
    }
  }
  async function save() {
    if (!t || !local || !local.edited || !ready || stale || inFlight.current) return
    inFlight.current = true
    persist(true)
    try {
      const next = await command('draft', {
        text: value,
        revision: rev,
        confirm: value.trim() === suggestion,
      })
      const entry = buffers.get(key)
      if (entry && entry.revision === rev) {
        const saved = { ...entry, revision: next.draft.revision, edited: entry !== local }
        if (saved.edited) buffers.set(key, saved)
        else buffers.delete(key)
        if (active.current) setLocal(saved.edited ? saved : undefined)
      }
      if (active.current) {
        onThread(next)
        confirm('')
      }
      return !next.draftIssue
    } catch (e) {
      if (active.current) {
        fail((e as Error).message)
        refresh()
      }
    } finally {
      inFlight.current = false
      if (active.current) persist(false)
    }
  }
  useEffect(() => {
    if (!local?.edited || !ready || !t || stale || busy || saving || problem || approval) return
    const timer = window.setTimeout(() => void save(), 650)
    return () => clearTimeout(timer)
  }, [local, ready, t?.check, stale, saving, problem, approval])
  async function prepareLab() {
    if (saving || !ready || stale || draftIssue) return
    work(true)
    try {
      if (t && local?.edited && !(await save())) return
      await api<InboxMessage>('messages', {
        action: 'draft_reply',
        id: m.id,
        revision: m.revision,
        reply: value.trim(),
      })

      await reload()
      refresh()
    } catch (e) {
      fail((e as Error).message)
    } finally {
      work(false)
    }
  }
  async function submit() {
    if (!approved || saving || busy || inFlight.current) return
    work(true)
    fail('')
    request.current ||= crypto.randomUUID()
    const submission = request.current
    try {
      let token = check
      if (t && local?.edited) {
        const next = await command('draft', {
          text: value,
          revision: rev,
          confirm: value.trim() === suggestion,
        })
        token = next.check
        buffers.delete(key)
        if (active.current) {
          onThread(next)
          setLocal(undefined)
        }
        if (next.draftIssue) {
          confirm('')
          return
        }
      }
      if (lab) {
        await api('wechat-lab', {
          action: 'wechat_reply',
          id: m.id,
          revision: m.revision,
          reply: value.trim(),
          confirmed: true,
          check: token,
        })
      } else {
        await api('chats', {
          action: 'chat_reply',
          id: room.id,
          messageId: m.id,
          revision: m.revision,
          text: value.trim(),
          nonce: submission,
          confirm: true,
          check: token,
        })
      }
      buffers.delete(key)
      if (active.current) {
        setLocal(undefined)
        confirm('')
        notify(lab ? '已记录模拟回复，未对外发送' : '已写入网页会话')
      }
    } catch (e) {
      if (active.current) {
        fail((e as Error).message)
        confirm('')
      }
    } finally {
      await reload()
      refresh()
      work(false)
    }
  }

  return (
    <div className="desk-stack">
      {room.lines.filter((l) => !l.reply).at(-1)?.messageId !== m.id && (
        <div className="desk-state">正在处理较早的来信「{m.text.slice(0, 70)}」</div>
      )}
      {t?.status === 'pending' && (
        <div className="desk-state" role="status">
          正在核对客户需求…
        </div>
      )}
      {t?.status === 'review' && t.reason && <div className="desk-state">{t.reason}</div>}
      {t?.status === 'select' && (
        <div className="desk-state">
          请先核对要修改的报价
          <select
            aria-label="选择本次关联报价"
            disabled={busyOrOld}
            className="field"
            value=""
            onChange={(e) => {
              if (e.target.value) void action('select', { quoteId: e.target.value })
            }}
          >
            <option value="">选择客户提到的报价</option>
            {s.quotes
              .filter(
                (q) =>
                  q.customerId === m.customerId &&
                  q.status !== 'won' &&
                  q.status !== 'lost' &&
                  !s.orders?.some((o) => o.quoteId === q.id)
              )
              .map((q) => (
                <option key={q.id} value={q.id}>
                  {q.id} · {q.title} V{q.version}
                </option>
              ))}
          </select>
        </div>
      )}
      {t && !t.pause && ['human', 'manual', 'failed', 'stale'].includes(t.status) && (
        <div className="desk-state">
          {t.status === 'human'
            ? '需要人工核对这条来信'
            : t.status === 'failed'
              ? '暂时无法核价，原消息已保存'
              : t.status === 'stale'
                ? t.reason || '报价或客户资料已更新，请重新核价。'
                : '等待人工回复'}
          {m.quoteId && t.status === 'stale' && mine && automatic && (
            <button
              className="link"
              disabled={busyOrOld}
              onClick={() => {
                if (
                  window.confirm(
                    '将这条消息关联到最新报价版本，并保留原稿供对照。请按已保存的明细人工核对，旧价格不会自动填入。'
                  )
                )
                  void action('review_saved', { quoteId: m.quoteId, confirm: true })
              }}
            >
              按最新版本核对
            </button>
          )}
          {mine && automatic && !m.quoteId && t.status !== 'human' && (
            <button className="link" disabled={busyOrOld} onClick={() => action('retry')}>
              {t.status === 'failed' ? '重试本轮' : '重新核价'}
            </button>
          )}
        </div>
      )}
      {t?.pause && (
        <div className="desk-state" role="status">
          {t.pause}
          {t.noContact ? '，已停止对外回复' : ' · 不再自动拟稿'}
        </div>
      )}
      {suggestion && !t?.pause && (
        <section className="desk-suggestion">
          <div className="desk-between">
            <div>
              <b>回复建议</b>{' '}
              <small>{t?.result?.engine === 'model' ? '已用模型核对 · ' : ''}仅内部可见</small>
            </div>
            {canCheckModel && (
              <button className="link" disabled={modelLocked} onClick={checkModel}>
                {checkingModel ? '模型核对中…' : '用模型核对'}
              </button>
            )}
            {mine && (
              <button disabled={!ready || saving || serverConflict} className="link" onClick={accept}>
                {value && value !== suggestion && !compare
                  ? '对比并更新'
                  : compare
                    ? '用新建议写稿'
                    : '采纳到草稿'}
              </button>
            )}
          </div>
          <p>{suggestion}</p>
          {compare && (
            <small>
              原稿保留在下方。使用新建议后，仍需核对发送。{' '}
              <button className="link" onClick={() => toggle(false)}>
                暂不更新
              </button>
            </small>
          )}
          <button className="link desk-open-facts" onClick={showFacts}>
            查看依据
          </button>
        </section>
      )}
      {problem && (
        <div className="desk-state" role="alert">
          {problem}{' '}
          <button
            className="link"
            onClick={() => {
              fail('')
              refresh()
            }}
          >
            刷新
          </button>
        </div>
      )}
      {mine && !t?.noContact && !room.closed ? (
        <footer>
          <div className="desk-between">
            <a className="link" href={'#inbox/' + m.id}>
              解析询价与草稿
            </a>
            {t?.sources && t.sources.length > 1 && <small>本轮 {t.sources.length} 条来信</small>}
            <small>
              {saving
                ? '保存中…'
                : local?.edited
                  ? '未保存'
                  : t?.draft.text
                    ? '个人草稿已保存'
                    : m.reply
                      ? s.user.personal
                        ? '已保存回复'
                        : '团队草稿'
                      : ''}
            </small>
          </div>
          {serverConflict ? (
            <div className="desk-warn">
              另一窗口已更新草稿，请核对后继续。<p>{data}</p>
              <button
                className="link"
                onClick={() => {
                  buffers.delete(key)
                  setLocal(undefined)
                  fail('')
                }}
              >
                使用已保存稿
              </button>
              <button
                className="link"
                onClick={() => {
                  const next = { ...local!, revision: rev }
                  buffers.set(key, next)
                  setLocal(next)
                  fail('')
                }}
              >
                保留本窗口文字
              </button>
            </div>
          ) : (
            staleText && (
              <div className="desk-warn">
                客户需求或报价依据已变化，原稿已保留。请核对后更新。
                <button
                  className="link"
                  onClick={() => {
                    previous.current = value
                    write('', true)
                  }}
                >
                  清空旧稿
                </button>
                {value.trim() !== t?.draft.text && (
                  <button className="link" onClick={() => write(value, true)}>
                    已根据新消息修改
                  </button>
                )}
              </div>
            )
          )}
          {previous.current && (
            <details>
              <summary>查看替换前文字</summary>
              <p>{previous.current}</p>
            </details>
          )}
          {draftIssue && (
            <div className="desk-guard desk-warn" role="alert">
              {draftIssue}
            </div>
          )}
          <textarea
            ref={editor}
            className="field"
            aria-label={lab ? '模拟回复草稿' : '网页回复'}
            maxLength={3000}
            value={value}
            placeholder={'回复' + (customer?.contact || customer?.name || '客户') + '…'}
            disabled={busy}
            onChange={(e) => write(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape') confirm('')
            }}
          />
          {!lab && t?.modelPreview && <section className="model-strip">{selector}</section>}
          {lab && m.reply !== value.trim() && value.trim() ? (
            <div className="desk-between">
              <small>仅保存在演示工作区，不会发送到微信</small>
              <button
                className="link"
                disabled={!ready || saving || stale || !!draftIssue || t?.status === 'stale'}
                onClick={prepareLab}
              >
                保存到模拟会话并核对
              </button>
            </div>
          ) : (
            <>
              {approved && (
                <div className="desk-preview">
                  <b>
                    {lab ? '微信模拟 · 仅本机' : '网页会话'} · {customer?.name}　{customer?.contact}
                  </b>
                  <small>回复「{m.text.slice(0, 110)}」</small>
                  <p>{value}</p>
                  <button className="link" onClick={() => confirm('')}>
                    返回修改
                  </button>
                </div>
              )}
              <div className="desk-between">
                <label>
                  <input
                    type="checkbox"
                    aria-label={lab ? '确认模拟回复' : '确认发给当前客户'}
                    disabled={!allowed || saving}
                    checked={approved}
                    onChange={(e) => confirm(e.target.checked ? previewKey : '')}
                  />
                  {lab ? ' 仅记录模拟回复' : ' 核对发送'}
                </label>
                <button
                  className="btn primary"
                  aria-label={lab ? '确认模拟回复并保存' : '发送回复'}
                  disabled={!approved || saving}
                  onClick={submit}
                >
                  {lab ? '确认模拟回复' : '发送给网页客户'}
                </button>
              </div>
            </>
          )}
        </footer>
      ) : (
        !mine && !room.closed && <div className="desk-state">接管后可人工回复，15 分钟未回复将自动释放。</div>
      )}
    </div>
  )
}
