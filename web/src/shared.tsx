import { createContext, useContext, useEffect, useRef } from 'react'
import type { ReactNode, MouseEvent } from 'react'
import { X, Check, ChevronRight, ExternalLink } from 'lucide-react'
import type { Quote, State, Status, Step, Member, Role, Product } from './types'

export const roleLabels: Record<Role, string> = {
  admin: '管理员',
  reviewer: '审核员',
  sales: '销售',
  demo: '演示用户',
}

export function canApprove(user: Member, q: Quote) {
  if (user.personal)
    return (
      user.role === 'admin' &&
      q.authorId === user.id &&
      (q.status === 'draft' || (q.status === 'pending' && q.submittedBy === user.id))
    )
  return (
    user.role === 'demo' ||
    ((user.role === 'admin' || user.role === 'reviewer') &&
      q.authorId !== user.id &&
      q.submittedBy !== user.id)
  )
}

export const labels: Record<Status, string> = {
  draft: '草稿',
  pending: '待审核',
  approved: '已审核',
  sent: '已报价',
  won: '已成交',
  lost: '未成交',
}
const personalLabels = { ...labels, pending: '待确认', approved: '已确认' }
export const QuoteLabels = createContext(labels)
export const useQuoteLabels = () => useContext(QuoteLabels)
export const workspaceLabels = (member: Member) => (member.personal ? personalLabels : labels)
export const money = (v: number, full = false) =>
  '¥' + (v / 100).toLocaleString('zh-CN', { minimumFractionDigits: full ? 2 : 0, maximumFractionDigits: 2 })
export const priceFor = (p: Product, n: number) =>
  p.tiers.reduce((a, v) => (n >= v.min ? v.price : a), p.tiers[0].price)
export const customer = (s: State, id: string) => s.customers.find((c) => c.id === id)?.name || '未知客户'
export const isOpen = (q: Quote) => q.status !== 'won' && q.status !== 'lost'
export function bump(day: string, n: number) {
  const d = new Date(day + 'T00:00:00Z')
  d.setUTCDate(d.getUTCDate() + n)
  return d.toISOString().slice(0, 10)
}
export function formatDate(s: string) {
  return s ? s.slice(5).replace('-', '/') : '—'
}
export function nav(page: string) {
  window.location.hash = page
}
// Bind a mounted workspace to one account, even when another tab changes the cookie.
let viewer = ''
export function bindViewer(id: string) {
  viewer = id
}
export function resetSession() {
  viewer = ''
  window.dispatchEvent(new Event('quoteflow:session-ended'))
}
function traceID(response: Response) {
  const id = response.headers.get('X-Trace-ID') || ''
  return /^[a-f0-9]{32}$/.test(id) ? id : ''
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string
  ) {
    super(message)
  }
}

export function requestError(response: Response, message: string) {
  const id = traceID(response)
  return new ApiError(response.status, id ? message + ' · Trace ID ' + id : message)
}

export const runStatuses: Record<string, string> = {
  success: '成功',
  error: '失败',
  fallback: '已降级',
  cancelled: '已取消',
}
export function RunStatus({ status }: { status: string }) {
  return (
    <span className="run-status" data-status={status}>
      {runStatuses[status] || status}
    </span>
  )
}

export function RunLink({ id, newTab = false }: { id?: string; newTab?: boolean }) {
  if (!id) return null
  return (
    <a
      className="link run-link"
      href={'#logs/' + id}
      target={newTab ? '_blank' : undefined}
      rel={newTab ? 'noopener noreferrer' : undefined}
    >
      查看运行轨迹 {newTab && <ExternalLink aria-label="新标签页打开" />}
    </a>
  )
}

function showWarning(message: string) {
  window.dispatchEvent(new CustomEvent('quoteflow:warning', { detail: message }))
}

export function downloadBlob(blob: Blob, filename: string) {
  const link = document.createElement('a')
  link.href = URL.createObjectURL(blob)
  link.download = filename
  link.click()
  window.setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}

// Fetch through the account-bound request helper to see trace headers on downloads, too.
export async function downloadSheet(event: MouseEvent<HTMLAnchorElement>) {
  if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
  const href = event.currentTarget.getAttribute('href')
  if (!href?.startsWith('/api/')) return
  event.preventDefault()
  try {
    const response = await request(href.slice(5))
    if (!response.ok) {
      const result = await response.json().catch(() => null)
      throw requestError(response, result?.error || '表格下载失败')
    }
    const name = response.headers.get('Content-Disposition')?.match(/filename="?([\w-]+\.xlsx)"?/i)?.[1]
    downloadBlob(await response.blob(), name || 'QuoteFlow.xlsx')
  } catch (error) {
    showWarning((error as Error).message)
  }
}

export async function request(url: string, init: RequestInit = {}) {
  const headers = new Headers(init.headers)
  const expected = viewer
  if (expected) headers.set('X-QuoteFlow-User', expected)
  const response = await fetch('/api/' + url, { ...init, headers })
  if (expected && expected === viewer && response.status === 401) resetSession()
  if (expected === viewer && response.headers.get('X-Trace-Storage') === 'failed') {
    const id = traceID(response)
    // Logout immediately reloads the page. Acknowledge the missing trace
    // before that reload without keeping an identifier across logins.
    if (url === 'auth/logout' && response.ok) window.alert('已退出登录，本次运行轨迹未能写入。')
    else
      showWarning('本次运行轨迹未能写入。请先核对操作结果，避免重复提交。' + (id ? ' · Trace ID ' + id : ''))
  }
  return response
}
export async function api<T>(
  url: string,
  payload?: unknown,
  onTrace?: (id: string) => void,
  signal?: AbortSignal
): Promise<T> {
  const response = await request(
    url,
    payload === undefined
      ? { signal }
      : {
          signal,
          method: 'POST',
          headers: {
            'Content-Type': payload instanceof File ? 'application/octet-stream' : 'application/json',
          },
          body: payload instanceof File ? payload : JSON.stringify(payload),
        }
  )
  const result = await response.json().catch(() => null)
  signal?.throwIfAborted()
  if (!response.ok || !result) throw requestError(response, result?.error || '操作失败，请检查本地服务')
  onTrace?.(response.headers.get('X-Trace-Storage') === 'failed' ? '' : traceID(response))
  return result
}
export function StatusTag({ q }: { q: Quote }) {
  const labels = useQuoteLabels()
  return (
    <span className={'tag ' + q.status}>
      <i />
      {labels[q.status]}
    </span>
  )
}
export function Avatar({ name }: { name: string }) {
  return <span className={'avatar tone' + (name.charCodeAt(0) % 6)}>{name.slice(0, 1)}</span>
}
export function Modal({ title, close, children }: { title: string; close: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const d = ref.current!
    d.showModal()
    return () => d.close()
  }, [])
  return (
    <dialog
      className="pop"
      aria-label={title}
      ref={ref}
      onCancel={(e) => {
        e.preventDefault()
        close()
      }}
      onClick={(e) => {
        if (e.target === ref.current) close()
      }}
    >
      <div>
        <header>
          <h2>{title}</h2>
          <button className="icon" aria-label="关闭" onClick={close}>
            <X />
          </button>
        </header>
        {children}
      </div>
    </dialog>
  )
}
export function Trace({ steps }: { steps: Step[] }) {
  return (
    <ol className="trace">
      {steps?.map(({ tool, detail }, i) => (
        <li key={i}>
          <Check size={14} />
          <div>
            <b>{tool}</b>
            <small>{detail}</small>
          </div>
        </li>
      ))}
    </ol>
  )
}
export function Nothing({ children }: { children: ReactNode }) {
  return <div className="empty">{children}</div>
}
export function Row({ q, s }: { q: Quote; s: State }) {
  return (
    <button className="qrow" onClick={() => nav('quote/' + q.id)}>
      <div>
        <b>{q.title}</b>
        <small>
          {q.id}　{customer(s, q.customerId)}
        </small>
      </div>
      <StatusTag q={q} />
      <ChevronRight size={16} />
    </button>
  )
}
export type Props = { s: State; notify: (text: string) => void; reload: () => Promise<void> }
