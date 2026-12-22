import { useEffect, useRef, useState } from 'react'
import { ArrowLeft, ArrowRight, Bell, Check, CheckCheck, Clock3, RefreshCw, Undo2 } from 'lucide-react'
import { api, Nothing, RunLink, Modal } from './shared'
import type { Props } from './shared'
import './reminders.css'

const sources = {
  follow: ['报价跟进', 'quote'],
  quiet: ['报价回看', 'quote'],
  ship: ['发货核对', 'orders'],
  collect: ['应收核对', 'receivables'],
  restock: ['补货预警', 'stock'],
}
const filters = { unread: '未读', later: '稍后', read: '已读' }
type Status = keyof typeof filters
type Reminder = {
  id: string
  key: string
  title: string
  detail: string
  status: Status
  kind: keyof typeof sources
  internal: boolean
  due?: string
  at: string
  until?: string
  traceId: string
  messageId?: string
  roomId?: string
}
type Page = {
  pulse: { checkedAt?: string; failed: boolean; traceId?: string }
  today: string
  unread: number
  pending: number
  items: Reminder[]
}
const clock = (time: string) => time.slice(5, 16).replace('T', ' ').replace('-', '/')

// The server resolves the exact originating message. Never guess by customer
// name, or turn a historical link into permission to send a new reply.
export function SourceLink({ row }: { row: Pick<Reminder, 'messageId' | 'roomId'> }) {
  if (!row.messageId) return null
  const id = encodeURIComponent(row.messageId)
  const href = row.roomId ? '#chats/' + encodeURIComponent(row.roomId) + '/' + id : '#inbox/' + id
  return (
    <a className="link" href={href}>
      查看原话
    </a>
  )
}

// A newer fetch wins, even if a previous request completes out of order
// while a member is marking an item as read or switching workspaces.
function useReminders(revision: number, summary = false) {
  const [page, setPage] = useState<Page>()
  const [loadError, fail] = useState('')
  const active = useRef<AbortController | null>(null)
  async function refresh() {
    active.current?.abort()
    const controller = new AbortController()
    active.current = controller
    try {
      const next = await api<Page>(
        summary ? 'reminders?summary=1' : 'reminders',
        undefined,
        undefined,
        controller.signal
      )
      if (active.current !== controller) return
      setPage(next)
      fail('')
    } catch (e) {
      if (!controller.signal.aborted) fail((e as Error).message)
    } finally {
      if (active.current === controller) active.current = null
    }
  }
  useEffect(() => {
    void refresh()
    const check = () => {
      if (document.visibilityState === 'visible' && !active.current) void refresh()
    }
    const timer = window.setInterval(check, 30000)
    document.addEventListener('visibilitychange', check)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', check)
      active.current?.abort()
      active.current = null
    }
  }, [revision, summary])
  return { page, loadError, refresh }
}

// On initial login establish a quiet baseline. Only a subsequent increase or
// an automatic check failure can raise a toast. No customer content is included.
export function ReminderBeacon({ s, notify }: Pick<Props, 's' | 'notify'>) {
  const { page } = useReminders(0, true)
  const last = useRef<{ actor: string; unread: number; failed: boolean } | null>(null)
  useEffect(() => {
    if (!page?.pulse.checkedAt || document.visibilityState !== 'visible') return
    const previous = last.current
    last.current = { actor: s.user.id, unread: page.unread, failed: page.pulse.failed }
    if (!previous || previous.actor !== s.user.id) return
    if (page.pulse.failed) {
      if (!previous.failed) notify('站内提醒检查异常，后台将重试。可在「今日待办」查看详情。')
    } else if (page.unread > previous.unread) {
      notify('新增 ' + (page.unread - previous.unread) + ' 条站内提醒，请从「今日待办」查看。')
    }
  }, [s.user.id, page, notify])
  return null
}

export function ReminderLink({ s }: Pick<Props, 's'>) {
  const { page, loadError } = useReminders(s.revision, true)
  const issue = !!loadError || page?.pulse.failed
  return (
    <a className="btn qfr-entry" href="#reminders">
      <Bell size={15} />
      站内提醒
      {issue ? (
        <span className="qfr-alert">检查异常</span>
      ) : (
        page && (page.unread > 0 ? <b>{page.unread}</b> : page.pending > 0 ? <small>待更新</small> : null)
      )}
    </a>
  )
}

export default function Reminders({ s, reload, notify, focus }: Props & { focus?: string }) {
  const { page, loadError, refresh } = useReminders(s.revision)
  const [status, setStatus] = useState<Status>('unread')
  const [working, setWorking] = useState(false)
  const [error, fail] = useState('')
  const [index, turn] = useState(0)
  const [finishing, finish] = useState<Reminder>()
  const quiet = s.user.personal && focus === 'quiet'
  const visible = page?.items.filter((row) => !quiet || row.kind === 'quiet')
  const rows = visible?.filter((row) => row.status === status) || []
  const currentTarget =
    finishing &&
    !loadError &&
    rows.find(
      (r) =>
        r.id === finishing.id &&
        r.kind === 'quiet' &&
        r.key === finishing.key &&
        r.status === finishing.status &&
        r.due === finishing.due &&
        r.detail === finishing.detail &&
        r.title === finishing.title
    )
  const last = Math.max(0, Math.ceil(rows.length / 15) - 1)
  const current = Math.min(index, last)
  async function change(action: 'scan' | 'read' | 'snooze' | 'restore' | 'done', row?: Reminder) {
    if (working) return
    setWorking(true)
    fail('')
    try {
      const result = await api<{ changed: boolean }>('reminders', {
        action,
        id: row?.id,
        status: row?.status,
      })
      if (result.changed) await reload()
      if (action === 'done') {
        finish(undefined)
        notify('本轮跟进已结束，没有向客户发送消息')
        return
      }
      notify(
        action === 'scan'
          ? result.changed
            ? '已更新提醒'
            : '提醒已是最新'
          : action === 'snooze'
            ? '30 分钟后重新提醒'
            : action === 'read'
              ? '已标为已读'
              : '已移回未读'
      )
    } catch (e) {
      fail((e as Error).message)
    } finally {
      await refresh()
      setWorking(false)
    }
  }
  const pulse = page?.pulse
  return (
    <section className="qfr-center">
      <div className="heading">
        <div className="titleline">
          <a href={quiet ? '#today/quiet' : '#today'} aria-label="返回今日待办" className="icon">
            <ArrowLeft />
          </a>
          <h1>站内提醒</h1>
        </div>
        <button className="btn" disabled={working} onClick={() => change('scan')}>
          <RefreshCw />
          {working ? '更新中…' : '立即检查'}
        </button>
      </div>
      <div className="qfr-runtime">
        <span>{pulse?.checkedAt ? '上次自动检查 ' + clock(pulse.checkedAt) : '等待首次自动检查'}</span>
        <span>
          服务运行时每分钟检查，重启后补查。{s.user.personal ? '只提醒你本人。' : '只提醒团队成员。'}
        </span>
      </div>
      {pulse?.failed && (
        <div className="warning" role="alert">
          上次自动检查或日志写入失败，后台将重试。请核对本机存储。 <RunLink id={pulse.traceId} />
        </div>
      )}
      {!!page?.pending && (
        <div className="qfr-pending">另有 {page.pending} 项等待检查，可点「立即检查」更新。</div>
      )}
      {loadError && (
        <div className="warning" role="alert">
          {loadError}{' '}
          <button className="link" onClick={refresh}>
            重试
          </button>
        </div>
      )}
      {error && !finishing && (
        <div className="warning" role="alert">
          {error}
        </div>
      )}
      <div className="qfr-filters" role="group" aria-label="提醒状态">
        {(Object.keys(filters) as Status[]).map((key) => (
          <button
            key={key}
            aria-pressed={key === status}
            onClick={() => {
              setStatus(key)
              turn(0)
            }}
          >
            {filters[key]} <span>{visible?.filter((item) => item.status === key).length ?? '…'}</span>
          </button>
        ))}
        {s.user.personal && (quiet || page?.items.some((r) => r.kind === 'quiet')) && (
          <a className="link qfr-quiet-filter" href={quiet ? '#reminders' : '#reminders/quiet'}>
            {quiet ? '查看全部提醒' : '筛选报价回看'}
          </a>
        )}
      </div>
      <p className="qfr-hint">
        {quiet ? (
          '报价回看仅供本人核对。已读和稍后提醒会保留原跟进日，结束本轮会清空日期。'
        ) : (
          <>
            {s.demo ? '演示区共享已读状态。' : '已读和稍后提醒只影响本人。'}
            标记已读不改变业务进度，事项办结后自动移出。
          </>
        )}
      </p>
      {!page ? (
        !loadError && <Nothing>正在读取提醒…</Nothing>
      ) : !rows.length ? (
        <Nothing>
          <Check size={16} /> 暂无{filters[status]}
          {quiet ? '报价回看' : ''}提醒
        </Nothing>
      ) : (
        <div className="qfr-list" aria-busy={working}>
          {rows.slice(current * 15, current * 15 + 15).map((row) => {
            const [name, route] = sources[row.kind]
            return (
              <article key={row.id} className="qfr-item">
                <div className="qfr-when">
                  <b>{name}</b>
                  {row.due && (
                    <time
                      dateTime={row.due}
                      className={row.due < page.today && !row.internal ? 'qfr-alert' : ''}
                    >
                      {row.due === page.today ? '今天' : row.due}
                    </time>
                  )}
                </div>
                <div className="qfr-copy">
                  <a href={'#' + route + '/' + encodeURIComponent(row.key)}>
                    {row.title || row.key}
                    {row.kind === 'quiet' && row.title && <small>{row.key}</small>}
                    <ArrowRight size={14} />
                  </a>
                  {row.internal && <span className="qfr-internal">仅内部核对</span>}
                  <p>{row.detail}</p>
                  <div className="qfr-meta">
                    <span>{row.until ? '重新提醒 ' + clock(row.until) : '生成于 ' + clock(row.at)}</span>
                    {row.kind === 'quiet' && <SourceLink row={row} />}
                    <RunLink id={row.traceId} />
                  </div>
                </div>
                <div className="actions">
                  {row.kind === 'quiet' && !row.internal && s.user.personal && (
                    <button
                      className="link"
                      disabled={working || !!loadError}
                      onClick={() => {
                        fail('')
                        finish(row)
                      }}
                    >
                      结束本轮
                    </button>
                  )}
                  {status === 'unread' && (
                    <button
                      className="link"
                      disabled={working || !!loadError}
                      onClick={() => change('snooze', row)}
                    >
                      <Clock3 />
                      30 分钟后提醒
                    </button>
                  )}
                  {status !== 'unread' && (
                    <button
                      className="link"
                      disabled={working || !!loadError}
                      onClick={() => change('restore', row)}
                    >
                      <Undo2 />
                      恢复未读
                    </button>
                  )}
                  {status !== 'read' && (
                    <button
                      className="btn"
                      disabled={working || !!loadError}
                      onClick={() => change('read', row)}
                    >
                      <CheckCheck />
                      标为已读
                    </button>
                  )}
                </div>
              </article>
            )
          })}
        </div>
      )}
      {finishing && (
        <Modal
          title="结束本轮跟进？"
          close={() => {
            if (!working) {
              finish(undefined)
              fail('')
            }
          }}
        >
          <h3>
            {finishing.title} · {finishing.key}
          </h3>
          <p>
            将清空这份报价的跟进日期{finishing.due ? '（' + finishing.due + '）' : ''}
            。报价仍保留，不会向客户发送消息。如需再次提醒，可在报价详情中重新设置日期。
          </p>
          {!currentTarget && (
            <p role="alert" className="warning">
              提醒已变化或暂时无法核对，请关闭后刷新。
            </p>
          )}
          {error && (
            <p role="alert" className="warning">
              {error}
            </p>
          )}
          <div className="end">
            <button
              className="btn"
              disabled={working}
              onClick={() => {
                finish(undefined)
                fail('')
              }}
            >
              取消
            </button>
            <button
              className="btn primary"
              disabled={working || !currentTarget}
              onClick={() => currentTarget && change('done', currentTarget)}
            >
              确认结束
            </button>
          </div>
        </Modal>
      )}
      {last > 0 && (
        <div className="end">
          <button className="btn" disabled={!current} onClick={() => turn(current - 1)}>
            上一页
          </button>
          <small>
            {current + 1} / {last + 1}
          </small>
          <button className="btn" disabled={current === last} onClick={() => turn(current + 1)}>
            下一页
          </button>
        </div>
      )}
    </section>
  )
}
