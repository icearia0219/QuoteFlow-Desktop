import { useEffect, useRef, useState } from 'react'
import { History, RefreshCw, Copy, Trash2, ArrowRight } from 'lucide-react'
import { api, ApiError, customer, isOpen, Modal, money, priceFor, Nothing, type Props } from './shared'
import type { Quote, Result, State } from './types'
import './inquiries.css'

export type Handoff = {
  route?: import('./ModelPicker').ModelRoute
  deskRoom?: string
  choice?: number
  message: string
  thread?: string[]
  res: Result
  source?: Quote
  restored?: boolean
  reviewed?: boolean
}
export type InquiryLaunch =
  | Handoff
  | {
      message: string
      customerId: string
      previousId?: string
      source?: Quote
      res?: never
    }

type AnalysisInput = {
  route?: import('./ModelPicker').ModelRoute
  messageId?: string
  messageRevision?: number
  message: string
  customerId: string
  current: Quote | null
  sourceTraceId?: string
}
type Entry = {
  traceId: string
  at: string
  customerId: string
  quoteId?: string
  message: string
  mode: string
  itemCount: number
  totalFen: number
  stale: boolean
  reason?: string
}
type Recent = { items: Entry[] }
const modeLabels: Record<string, string> = {
  compare: '方案对比',
  new: '新建报价',
  update: '调整报价',
  simulate: '价格试算',
  followup: '跟进建议',
}
const clock = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
})

// A stop is local to the active request. The server may already have saved a
// snapshot, so only the read-only list may refresh after cancellation.
export function useAnalysis(
  fail: (message: string) => void,
  reload: Props['reload'],
  onConflict?: (reason: string) => void
) {
  const request = useRef<AbortController | null>(null)
  const [analyzing, working] = useState(false)
  const [paused, pause] = useState(false)
  useEffect(() => {
    const leave = () => {
      request.current?.abort()
      request.current = null
      working(false)
    }
    window.addEventListener('hashchange', leave)
    return () => {
      window.removeEventListener('hashchange', leave)
      request.current?.abort()
      request.current = null
    }
  }, [])
  function stop() {
    if (!request.current) return
    request.current.abort()
    request.current = null
    working(false)
    pause(true)
  }
  async function analyze(input: AnalysisInput, complete: (result: Result) => void) {
    if (request.current) return
    const controller = new AbortController()
    request.current = controller
    const hash = location.hash
    const active = () => request.current === controller && location.hash === hash
    fail('')
    pause(false)
    working(true)
    try {
      const next = await api<Result>('analyze', input, undefined, controller.signal)
      if (!active()) return
      complete(next)
      void reload()
    } catch (e) {
      if (!active()) return
      if (e instanceof ApiError && e.status === 409) {
        ;(onConflict || fail)(e.message)
        void reload()
      } else fail((e as Error).message)
    } finally {
      if (request.current === controller) {
        request.current = null
        working(false)
      }
    }
  }
  return { analyze, analyzing, paused, stop, clearPause: () => pause(false) }
}

export async function prepareReprice(
  item: Pick<Entry, 'customerId' | 'message' | 'quoteId'>,
  signal?: AbortSignal
): Promise<InquiryLaunch> {
  // Repricing starts from today's workspace and only pre-fills the last
  // input. Never hydrate the expired prices, reply or previous proposal.
  const current = await api<State>('state', undefined, undefined, signal)
  if (!current.customers.some((c) => c.id === item.customerId))
    throw new Error('客户已不存在。请复制消息，选择客户后重新询价。')
  const source = current.quotes.find(
    (q) =>
      q.id === item.quoteId &&
      q.customerId === item.customerId &&
      isOpen(q) &&
      q.items.every((row) => {
        const product = current.products.find((p) => p.id === row.productId)
        return (
          product &&
          product.name === row.name &&
          product.unit === row.unit &&
          product.sku === row.sku &&
          priceFor(product, row.qty) === row.standard
        )
      })
  )
  return { message: item.message, customerId: item.customerId, source, previousId: item.quoteId }
}

type RecentProps = {
  s: State
  open: (v: InquiryLaunch) => void
  dirty: boolean
  disabled: boolean
  paused: boolean
  activeId?: string
  onExpired?: (reason: string) => void
}

export function RecentInquiries({ s, open, dirty, disabled, paused, activeId, onExpired }: RecentProps) {
  const [items, list] = useState<Entry[]>([])
  const [visible, toggle] = useState(false)
  const [version, refresh] = useState(0)
  const [pending, wait] = useState(false)
  const [error, fail] = useState('')
  const [notice, inform] = useState('')
  const action = useRef<AbortController | null>(null)
  const reload = () => refresh((n) => n + 1)

  useEffect(() => {
    const controller = new AbortController()
    api<Recent>('inquiries', undefined, undefined, controller.signal)
      .then((data) => {
        if (controller.signal.aborted) return
        const entries = data.items || []
        list(entries)
        const active = entries.find((item) => item.traceId === activeId)
        if (active?.stale) onExpired?.(active.reason || '相关数据已变化，请重新核价。')
        else if (activeId && !active) onExpired?.('这次解析已保存、移除、到期，或已在其他页面继续。')
        fail('')
      })
      .catch((e: Error) => {
        if (!controller.signal.aborted) fail(e.message)
      })
    return () => controller.abort()
  }, [s.revision, s.today, activeId, onExpired, paused, visible, version])
  useEffect(
    () => () => {
      action.current?.abort()
    },
    []
  )
  const recent = items.filter((item) => item.traceId !== activeId || item.stale)
  function close() {
    action.current?.abort()
    action.current = null
    wait(false)
    toggle(false)
    inform('')
  }
  async function choose(item: Entry, discard = false) {
    if (disabled || action.current) return
    if (discard) {
      if (!confirm('确定从待续询价中移除这次解析？移除后无法恢复，已保存的报价和业务日志不受影响。')) return
    } else if (
      dirty &&
      !confirm('切换到「' + customer(s, item.customerId) + '」的询价会放弃当前未保存的编辑和输入，确定继续？')
    )
      return
    const controller = new AbortController()
    const hash = location.hash
    action.current = controller
    const active = () => !controller.signal.aborted && hash === location.hash
    const path = 'inquiries/' + encodeURIComponent(item.traceId)
    wait(true)
    inform('')
    try {
      if (discard) {
        await api(path + '/discard', {})
        if (!active()) return
        list((rows) => rows.filter((r) => r.traceId !== item.traceId))
        if (recent.length === 1) close()
        else inform('已移除待续询价。')
        reload()
        return
      }
      let launch: InquiryLaunch
      if (item.stale) {
        launch = await prepareReprice(item, controller.signal)
        if (!active()) return
      } else {
        const snapshot = await api<Handoff>(path, undefined, undefined, controller.signal)
        if (!active()) return
        const draft = snapshot.res.draft
        if (
          snapshot.res.traceId !== item.traceId ||
          draft.customerId !== item.customerId ||
          (draft.id || '') !== (item.quoteId || '') ||
          (snapshot.source?.id || '') !== (item.quoteId || '') ||
          (snapshot.source && snapshot.source.customerId !== item.customerId)
        ) {
          throw new Error('客户或关联报价与所选询价不一致，已保留当前内容。')
        }
        launch = { ...snapshot, restored: true }
      }
      close()
      open(launch)
    } catch (e) {
      if (active()) {
        inform((e as Error).message)
        reload()
      }
    } finally {
      if (action.current === controller) {
        action.current = null
        wait(false)
      }
    }
  }
  if (!recent.length && !visible && !paused && !error) return null
  return (
    <div className="inquiry-recent">
      {paused && (
        <p role="status" className="analysis-paused">
          已停止解析，输入已保留。可以重新解析，若服务已完成，可刷新待续询价后恢复。
        </p>
      )}
      {!visible && error && <p role="alert">无法读取待续询价。{error}</p>}
      {!!recent.length && (
        <button
          className="link inquiry-toggle"
          aria-label="继续上次询价"
          aria-haspopup="dialog"
          disabled={disabled}
          onClick={() => toggle(true)}
        >
          <History />
          继续上次询价 <span>{recent.length}</span>
        </button>
      )}
      {(paused || error) && (
        <button className="link" onClick={reload} disabled={disabled}>
          <RefreshCw />
          刷新待续询价
        </button>
      )}
      {visible && (
        <Modal title="最近的未保存询价" close={close}>
          <section className="inquiry-history">
            <p>
              只恢复解析成功时的内容，不含之后的手动修改。每人最多保留 10 条询价，每条可恢复最近 20
              轮消息，保留 7 天。
              {s.demo && '演示记录仅限当前演示会话。'}
            </p>
            {(notice || error) && (
              <div className="warning" role="status">
                {notice || error}
              </div>
            )}
            {!recent.length && !error && <Nothing>暂无待续询价</Nothing>}
            <ul>
              {recent.map((item) => (
                <li
                  key={item.traceId}
                  className="inquiry-entry"
                  data-trace-id={item.traceId}
                  data-stale={item.stale}
                >
                  <div className="inquiry-meta">
                    <b>{customer(s, item.customerId)}</b>
                    <time dateTime={item.at} title="北京时间">
                      {clock.format(new Date(item.at))}
                    </time>
                  </div>
                  <small>
                    {item.quoteId && item.quoteId + ' · '}
                    {modeLabels[item.mode] || '询价'}
                    {item.mode !== 'compare' && ' · ' + item.itemCount + ' 项'}
                    {item.mode !== 'compare' && !item.stale && ' · ' + money(item.totalFen, true)}
                  </small>
                  <p>{item.message}</p>
                  {item.stale && (
                    <div className="inquiry-expired">
                      已失效 · {item.reason || '请重新核价。'} 仅带入最后一条消息，核对后再解析。
                    </div>
                  )}
                  <div className="actions">
                    <button className="link" disabled={pending} onClick={() => choose(item, true)}>
                      <Trash2 />
                      移除
                    </button>
                    <div className="grow" />
                    {item.stale && (
                      <button
                        className="link"
                        disabled={pending}
                        onClick={async () => {
                          try {
                            await navigator.clipboard.writeText(item.message)
                            inform('已复制原消息。')
                          } catch {
                            inform('请选中原消息手动复制。')
                          }
                        }}
                      >
                        <Copy />
                        复制原消息
                      </button>
                    )}
                    <button className="btn" disabled={pending} onClick={() => choose(item)}>
                      {item.stale ? '重新核价' : '恢复询价'}
                      <ArrowRight />
                    </button>
                  </div>
                </li>
              ))}
            </ul>
          </section>
        </Modal>
      )}
    </div>
  )
}
