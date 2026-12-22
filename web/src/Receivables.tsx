import { useEffect, useState, type FormEvent } from 'react'
import { ArrowRight, CalendarDays, Copy, Download, MessageSquareText, RefreshCw } from 'lucide-react'
import {
  api,
  ApiError,
  downloadBlob,
  Modal,
  Nothing,
  request,
  requestError,
  RunLink,
  type Props,
} from './shared'
import { yuan } from './order'
import { OrderDialog } from './OrderActions'
import type { Order } from './types'
import './receivables.css'

type Plan = {
  revision: number
  depositDue: string
  finalDue: string
  note: string
  onHold: boolean
  ownerId: string
  ownerName: string
  updatedAt: string
  traceId: string
}
type Line = {
  orderId: string
  orderRevision: number
  customerId: string
  customer: string
  title: string
  kind: '全款' | '定金' | '尾款'
  amount: number
  paid: number
  due: string
  status: string
  overdueDays: number
  deposit: number
  depositLeft: number
  balance: number
  blocked: string
  plan: Plan
}
type Ledger = { day: string; revision: number; rows: Line[] }
const statuses = ['', '已逾期', '今日应收', '未到期', '未约定']
function remaining(rows: Line[]) {
  return rows.reduce((sum, row) => sum + BigInt(row.amount - row.paid), 0n)
}
function snapshot(data: Ledger) {
  return { revision: String(data.revision), day: data.day }
}

function EditPlan({
  row,
  user,
  close,
  saved,
  changed,
}: {
  row: Line
  user: Props['s']['user']
  close: () => void
  saved: () => void
  changed: boolean
}) {
  const { plan } = row
  const [depositDue, setDeposit] = useState(plan.depositDue)
  const [finalDue, setFinal] = useState(plan.finalDue)
  const [note, setNote] = useState(plan.note)
  const [takeOver, setTakeOver] = useState(false)
  const [onHold, setOnHold] = useState(plan.onHold)
  const [error, fail] = useState('')
  const [blocked, block] = useState(false)
  const [busy, setBusy] = useState(false)
  const stale = blocked || changed
  const invalid = !!(depositDue && finalDue && depositDue > finalDue)
  async function save(e: FormEvent) {
    e.preventDefault()
    if (invalid || busy || stale) return
    setBusy(true)
    fail('')
    try {
      await api<Plan>('receivables', {
        orderId: row.orderId,
        orderRevision: row.orderRevision,
        revision: plan.revision,
        depositDue,
        finalDue,
        note,
        onHold,
        takeOver,
      })
      saved()
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) block(true)
      fail((err as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      title="收款约定"
      close={() => {
        if (!busy) close()
      }}
    >
      <form className="ar-edit" onSubmit={save}>
        <div className="ar-context">
          <strong>
            {row.customer} · {row.title}
          </strong>
          <small>
            {row.orderId}　未收 {yuan(row.balance)}
          </small>
        </div>
        <div className="ar-dates">
          {!!row.deposit && (
            <label>
              定金日
              <input
                type="date"
                className="field"
                value={depositDue}
                disabled={!row.depositLeft || busy}
                onChange={(e) => setDeposit(e.target.value)}
              />
            </label>
          )}
          <label>
            {row.deposit ? '尾款日' : '全款日'}
            <input
              type="date"
              className="field"
              value={finalDue}
              disabled={busy}
              onChange={(e) => setFinal(e.target.value)}
            />
          </label>
        </div>
        <small>尚未约定可留空。修改日期不会登记收款或改变发货条件。</small>
        {invalid && (
          <div role="alert" className="warning">
            尾款日不能早于定金日。
          </div>
        )}
        <div className="ar-responsible">
          <span>跟进人　{takeOver || !plan.ownerId ? user.name : plan.ownerName}</span>
          {plan.ownerId && plan.ownerId !== user.id && (
            <label>
              <input type="checkbox" checked={takeOver} onChange={(e) => setTakeOver(e.target.checked)} />
              由我接手跟进
            </label>
          )}
        </div>
        <label>
          内部备注
          <textarea
            className="field"
            rows={3}
            maxLength={240}
            placeholder="记录对账进展，仅工作区内可见"
            value={note}
            onChange={(e) => setNote(e.target.value)}
          />
        </label>
        <label className="ar-hold">
          <input type="checkbox" checked={onHold} onChange={(e) => setOnHold(e.target.checked)} />
          暂停此订单的对客话术
        </label>
        {row.blocked === '等待客户主动联系' && <small>客户约定的等待期仍有效，无法在这里解除。</small>}
        {!!plan.traceId && (
          <div className="ar-responsible">
            <small>上次修改于 {plan.updatedAt.slice(0, 16).replace('T', ' ')}</small>
            <RunLink id={plan.traceId} />
          </div>
        )}
        {(error || stale) && (
          <div role="alert" className="warning">
            {error || '订单或约定已更新，请重新核对。'}
          </div>
        )}
        <div className="actions">
          <button type="button" className="btn" disabled={busy} onClick={close}>
            {stale ? '关闭并刷新' : '取消'}
          </button>
          <button className="btn primary" disabled={busy || stale || invalid}>
            {busy ? '保存中…' : '保存约定'}
          </button>
        </div>
      </form>
    </Modal>
  )
}

function CheckMessage({
  row,
  data,
  close,
  notify,
  changed,
}: {
  row: Line
  data: Ledger
  changed: boolean
  close: () => void
  notify: Props['notify']
}) {
  const [text, preview] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, fail] = useState('')
  const url =
    'receivables?' +
    new URLSearchParams({ ...snapshot(data), order: row.orderId, kind: row.kind, draft: '1' })
  useEffect(() => {
    const controller = new AbortController()
    api<{ text: string }>(url, undefined, undefined, controller.signal)
      .then((d) => preview(d.text))
      .catch((e) => {
        if (!controller.signal.aborted) fail(e.message)
      })
    return () => controller.abort()
  }, [url])
  async function copy() {
    if (!text || busy || changed) return
    setBusy(true)
    fail('')
    try {
      // Another team member may have recorded a payment or paused contact.
      const latest = await api<{ text: string }>(url)
      if (latest.text !== text) throw Error('应收记录已变化，请关闭后重新核对。')
      try {
        await navigator.clipboard.writeText(text)
      } catch {
        fail('剪贴板不可用，请核对上方内容后手动复制。')
        return
      }
      notify('已复制核对话术，请确认客户和收款记录后自行发送')
      close()
    } catch (e) {
      preview('')
      fail((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      title="核对话术"
      close={() => {
        if (!busy) close()
      }}
    >
      <div className="ar-edit">
        <div className="ar-context">
          <strong>
            {row.customer} · {row.kind}
          </strong>
          <small>
            {row.title}　{row.orderId}
          </small>
        </div>
        {changed ? (
          <div role="alert" className="warning">
            收款记录已更新，请关闭后重新核对。
          </div>
        ) : text ? (
          <div className="ar-message">{text}</div>
        ) : (
          !error && <small>正在核对最新收款记录…</small>
        )}
        {error && (
          <div role="alert" className="warning">
            {error}
          </div>
        )}
        <small>仅供核对账款。请先核对收件人和联系方式，系统不会自动发送。</small>
        <div className="actions">
          <button className="btn" disabled={busy} onClick={close}>
            关闭
          </button>
          <button className="btn primary" disabled={!text || busy || changed} onClick={copy}>
            <Copy />
            复制话术
          </button>
        </div>
      </div>
    </Modal>
  )
}

export default function Receivables({ s, reload, notify, id = '' }: Props & { id?: string }) {
  const [data, setData] = useState<Ledger>()
  const [status, setStatus] = useState('')
  const [customer, setCustomer] = useState('')
  const [error, fail] = useState('')
  const [busy, setBusy] = useState(true)
  const [exporting, setExporting] = useState(false)
  const [refresh, rerun] = useState(0)
  const [page, go] = useState(1)
  const [editing, edit] = useState<Line>()
  const [draft, showDraft] = useState<{ row: Line; data: Ledger }>()
  const [receipt, receive] = useState<Order>()
  const update = () => {
    rerun((n) => n + 1)
    void reload()
  }
  useEffect(() => {
    const controller = new AbortController()
    setBusy(true)
    fail('')
    api<Ledger>('receivables', undefined, undefined, controller.signal)
      .then(setData)
      .catch((e) => {
        if (!controller.signal.aborted) fail(e.message)
      })
      .finally(() => {
        if (!controller.signal.aborted) setBusy(false)
      })
    return () => controller.abort()
  }, [refresh, s.revision, s.today])

  const scoped = (data?.rows || []).filter((r) => !id || r.orderId === id)
  const customers = new Map(scoped.map((r) => [r.customerId, r.customer]))
  const selected = scoped.filter((r) => !customer || customer === r.customerId)
  const rows = selected.filter((r) => !status || status === r.status)
  const latest = editing && data?.rows.find((r) => r.orderId === editing.orderId)
  const changed =
    !!editing &&
    (latest?.orderRevision !== editing.orderRevision || latest.plan.revision !== editing.plan.revision)
  const size = 10
  const pages = Math.max(1, Math.ceil(rows.length / size))
  const current = Math.min(pages, page)
  const disabled = busy || !!error
  const reset = () => {
    setCustomer('')
    setStatus('')
    go(1)
  }

  async function download() {
    if (!data || disabled || !rows.length || exporting) return
    setExporting(true)
    try {
      const params = new URLSearchParams({ ...snapshot(data), customer, status, order: id })
      const res = await request('receivables.xlsx?' + params)
      if (!res.ok) {
        const body = await res.json().catch(() => null)
        throw requestError(res, body?.error || '导出失败，请重试')
      }
      downloadBlob(await res.blob(), '应收对账-' + data.day + '.xlsx')
    } catch (e) {
      notify((e as Error).message)
    } finally {
      setExporting(false)
    }
  }
  return (
    <div className="ar-page">
      <div className="heading">
        <div>
          <h1>应收跟踪</h1>
          <p>{data?.day || s.today}　定金与尾款按各自约定日统计</p>
        </div>
        <div className="actions">
          <button className="icon" aria-label="刷新应收" disabled={busy} onClick={update}>
            <RefreshCw />
          </button>
          <button className="btn" disabled={!rows.length || disabled || exporting} onClick={download}>
            <Download />
            {exporting ? '导出中…' : '导出对账'}
          </button>
        </div>
      </div>
      {id && (
        <div className="ar-scope">
          订单 {id}{' '}
          <a className="link" href="#receivables">
            查看全部应收 <ArrowRight />
          </a>
        </div>
      )}
      {error && (
        <div role="alert" className="warning">
          {error}{' '}
          <button className="link" onClick={update}>
            重试
          </button>
        </div>
      )}
      {!data ? (
        busy && <Nothing>正在核对收款记录…</Nothing>
      ) : !scoped.length ? (
        <section className="panel">
          <Nothing>
            {id ? '该订单暂无未收款项。' : '暂无未收款项。转单后可在这里约定收款日期。'}{' '}
            <a className="link" href={id ? '#orders/' + id : '#orders'}>
              查看订单
              <ArrowRight />
            </a>
          </Nothing>
        </section>
      ) : (
        <>
          <div className="ar-totals" role="group" aria-label="按到期状态筛选">
            {statuses.map((key) => (
              <button
                key={key}
                aria-pressed={status === key}
                data-status={key}
                onClick={() => {
                  setStatus(key)
                  go(1)
                }}
              >
                <span>{key || '未收合计'}</span>
                <strong>{yuan(remaining(selected.filter((r) => !key || key === r.status)))}</strong>
              </button>
            ))}
          </div>
          <section className="panel">
            <div className="toolbar">
              <select
                className="field compact"
                aria-label="筛选应收客户"
                value={customer}
                onChange={(e) => {
                  setCustomer(e.target.value)
                  go(1)
                }}
              >
                <option value="">全部客户</option>
                {customer && !customers.has(customer) && <option value={customer}>该客户无未收款项</option>}
                {[...customers].map(([key, name]) => (
                  <option key={key} value={key}>
                    {name}
                  </option>
                ))}
              </select>
              <small>
                按筛选导出 · {rows.length} 笔 · {yuan(remaining(rows))}
              </small>
            </div>
            {!!rows.length && (
              <table className="ar-table" aria-label="未收款项">
                <thead>
                  <tr>
                    <th>客户 / 订单</th>
                    <th>收款日</th>
                    <th>本期未收</th>
                    <th>跟进人</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.slice((current - 1) * size, current * size).map((row) => {
                    const order = s.orders?.find((o) => o.id === row.orderId)
                    const canReceive = row.kind !== '尾款' || !row.depositLeft
                    return (
                      <tr key={row.orderId + row.kind} data-status={row.status}>
                        <td>
                          <a href={'#orders/' + row.orderId}>
                            <b>{row.customer}</b> · {row.kind}
                            <small>
                              {row.title} <ArrowRight size={12} />
                            </small>
                            <small>{row.orderId}</small>
                          </a>
                        </td>
                        <td>
                          <span>
                            {row.status}
                            {row.overdueDays ? ' ' + row.overdueDays + ' 天' : ''}
                          </span>
                          <small>{row.due || '日期待确认'}</small>
                        </td>
                        <td>
                          <b>{yuan(row.amount - row.paid)}</b>
                          <small>已收 {yuan(row.paid)}</small>
                        </td>
                        <td>
                          {row.plan.ownerName || '待认领'}
                          {row.blocked && <small>{row.blocked}</small>}
                        </td>
                        <td>
                          <div className="actions">
                            <button className="link" disabled={disabled} onClick={() => edit(row)}>
                              <CalendarDays />
                              {row.plan.revision ? '修改约定' : '设置约定'}
                            </button>
                            {!row.blocked && (
                              <button
                                className="link"
                                disabled={disabled}
                                onClick={() => showDraft({ row, data })}
                              >
                                <MessageSquareText />
                                核对话术
                              </button>
                            )}
                            {canReceive && (
                              <button
                                className="link"
                                disabled={disabled}
                                onClick={() => {
                                  if (!order || order.revision !== row.orderRevision) {
                                    notify('订单已更新，请刷新核对后登记')
                                    update()
                                  } else receive(order)
                                }}
                              >
                                登记收款
                              </button>
                            )}
                          </div>
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            )}
            {!rows.length && (
              <Nothing>
                暂无符合条件的款项{' '}
                <button className="link" onClick={reset}>
                  清除筛选
                </button>
              </Nothing>
            )}
            {pages > 1 && (
              <div className="paging">
                <button className="btn" disabled={current === 1} onClick={() => go(current - 1)}>
                  上一页
                </button>
                {current} / {pages}
                <button className="btn" disabled={current === pages} onClick={() => go(current + 1)}>
                  下一页
                </button>
              </div>
            )}
          </section>
        </>
      )}
      {editing && (
        <EditPlan
          row={editing}
          user={s.user}
          changed={changed}
          close={() => {
            edit(undefined)
            update()
          }}
          saved={() => {
            edit(undefined)
            notify('收款约定已保存')
            update()
          }}
        />
      )}
      {draft && (
        <CheckMessage
          {...draft}
          changed={data?.revision !== draft.data.revision || data?.day !== draft.data.day || !!error}
          close={() => {
            showDraft(undefined)
            update()
          }}
          notify={notify}
        />
      )}
      {receipt && (
        <OrderDialog
          s={s}
          reload={reload}
          notify={notify}
          close={() => {
            receive(undefined)
            rerun((n) => n + 1)
          }}
          target={{ action: 'receive', order: receipt }}
        />
      )}
    </div>
  )
}
