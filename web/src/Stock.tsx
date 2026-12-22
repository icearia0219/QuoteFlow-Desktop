import { useEffect, useRef, useState } from 'react'
import {
  ArrowDownToLine,
  ArrowLeft,
  ArrowRight,
  ChevronLeft,
  ChevronRight,
  RefreshCw,
  Search,
} from 'lucide-react'
import { api, ApiError, Modal, Nothing, RunLink, type Props } from './shared'
import './stock.css'

type Balance = { stock: number; reserved: number; safety: number; unit: string }
type Row = Balance & {
  id: string
  sku: string
  name: string
  available: number
  shortfall: number
  revision: number
}
type Action = 'restock' | 'count' | 'threshold'
type Movement = {
  action: Action | 'reserve' | 'ship' | 'release' | 'catalog' | 'import'
  before: Balance
  after: Balance
  reason: string
  actorName: string
  orderId?: string
  reference?: string
  traceId: string
  at: string
}
type HistoryPage = {
  row: Row
  holds: { orderId: string; qty: number }[]
  items: Movement[]
  total: number
  page: number
  pages: number
}
type Edit = { row: Row; action: Action }
const labels = {
  restock: '采购入库',
  count: '盘点库存',
  threshold: '设置安全库存',
  reserve: '订单预占',
  ship: '发货出库',
  release: '取消预占',
  catalog: '商品维护',
  import: '目录导入',
}
const titles = { restock: '本次入库数量', count: '实盘在库总量', threshold: '安全库存数量' }
const confirmText = { restock: '确认入库', count: '确认盘点', threshold: '保存安全库存' }
const fmt = (n: number) => n.toLocaleString('zh-CN')
const dateTime = (at: string) =>
  new Date(at).toLocaleString('sv-SE', { timeZone: 'Asia/Shanghai' }).slice(0, 16)

function StockDialog({
  edit: { row, action },
  close,
  done,
}: {
  edit: Edit
  close: () => void
  done: (text: string) => void
}) {
  const inbound = action === 'restock'
  const limit = action === 'threshold'
  const [input, change] = useState('')
  const [reference, setRef] = useState('')
  const [reason, explain] = useState('')
  const [busy, wait] = useState(false)
  const [error, fail] = useState('')
  const [blocked, block] = useState(false)
  const sending = useRef(false)
  const [checked, check] = useState(false)
  const qty = Number(input)
  const valid = /^\d{1,7}$/.test(input) && qty <= 1_000_000
  const stock = inbound ? row.stock + qty : limit ? row.stock : qty
  const safety = limit ? qty : row.safety
  const lowering = action === 'count' && stock < row.stock
  const shortage = Math.max(0, safety - (stock - row.reserved))
  const hint = !valid
    ? '请填写 0 到 1,000,000 的整数'
    : inbound && qty === 0
      ? '入库数量须大于零'
      : stock > 1_000_000
        ? '入库后在库量不能超过 1,000,000'
        : stock < row.reserved
          ? '实盘数量低于预占量，请先核对未发货订单'
          : limit && qty === row.safety
            ? '安全库存没有变化'
            : ''
  const disabled =
    !!hint || !reason.trim() || (inbound && !reference.trim()) || (lowering && !checked) || busy || blocked
  async function save() {
    if (disabled || sending.current) return
    sending.current = true
    wait(true)
    fail('')
    try {
      await api<Movement>('stock', {
        action,
        productId: row.id,
        revision: row.revision,
        quantity: qty,
        reason: reason.trim(),
        reference: inbound ? reference.trim() : undefined,
      })
      done({ restock: '已登记采购入库', count: '已记录盘点结果', threshold: '已更新安全库存' }[action])
    } catch (e) {
      const validation = e instanceof ApiError && e.status === 400
      fail((e as Error).message + (validation ? '' : '。请先核对最新库存和流水，避免重复操作。'))
      block(!validation)
    } finally {
      sending.current = false
      wait(false)
    }
  }
  return (
    <Modal
      title={labels[action]}
      close={() => {
        if (!sending.current) close()
      }}
    >
      <form
        className="stock-dialog"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        <fieldset disabled={busy || blocked} onInput={() => fail('')}>
          <strong>{row.name}</strong>
          <small>
            {row.sku} · 在库 {fmt(row.stock)} {row.unit} · 已预占 {fmt(row.reserved)} {row.unit}
          </small>
          {inbound && (
            <label>
              入库单号
              <input
                className="field"
                value={reference}
                onChange={(e) => setRef(e.target.value)}
                maxLength={80}
                placeholder="同一商品不可重复使用单号"
              />
            </label>
          )}
          <label>
            {titles[action]}（{row.unit}）
            <input
              className="field"
              inputMode="numeric"
              maxLength={8}
              value={input}
              onChange={(e) => {
                change(e.target.value)
                check(false)
              }}
              placeholder={
                limit
                  ? '填 0 关闭补货提醒'
                  : action === 'count'
                    ? '含未发货订单预占的实物数量'
                    : '按实际到货数量登记'
              }
            />
          </label>
          {inbound && row.shortfall > 0 && row.stock + row.shortfall <= 1_000_000 && (
            <button type="button" className="link stock-fill" onClick={() => change(String(row.shortfall))}>
              填入建议补货量 {fmt(row.shortfall)} {row.unit}
            </button>
          )}
          {input &&
            (hint ? (
              <p className="stock-error" role="alert">
                {hint}
              </p>
            ) : (
              <div className="stock-preview" role="status">
                <b>
                  {limit ? '安全库存' : '在库量'}　{fmt(limit ? row.safety : row.stock)} →{' '}
                  {fmt(limit ? safety : stock)} {row.unit}
                </b>
                <small>
                  可用 {fmt(stock - row.reserved)} {row.unit} ·{' '}
                  {shortage
                    ? '仍需补货 ' + fmt(shortage) + ' ' + row.unit
                    : safety
                      ? '达到安全库存'
                      : '未设置安全库存'}
                </small>
              </div>
            ))}
          <label>
            操作原因
            <input
              className="field"
              value={reason}
              onChange={(e) => explain(e.target.value)}
              maxLength={120}
              placeholder={inbound ? '供应商到货验收' : limit ? '旺季备货' : '月末实盘或破损核销'}
            />
          </label>
          {lowering && !hint && (
            <label className="inline">
              <input type="checkbox" checked={checked} onChange={(e) => check(e.target.checked)} />
              确认减少在库量 {fmt(row.stock - stock)} {row.unit}
            </label>
          )}
        </fieldset>
        {error && (
          <div className="warning" role="alert">
            {error}
          </div>
        )}
        <div className="end">
          <button type="button" className="btn" onClick={close} disabled={busy}>
            取消
          </button>
          {blocked ? (
            <button className="btn primary" type="button" onClick={() => done('请核对库存流水')}>
              刷新核对
            </button>
          ) : (
            <button className="btn primary" type="submit" disabled={disabled}>
              {busy ? '正在保存…' : confirmText[action]}
            </button>
          )}
        </div>
      </form>
    </Modal>
  )
}

function Pager({
  page,
  pages,
  total,
  go,
}: {
  page: number
  pages: number
  total: number
  go: (v: number) => void
}) {
  return (
    <div className="paging">
      <span>共 {total} 条</span>
      <button aria-label="上一页" className="icon" disabled={page <= 1} onClick={() => go(page - 1)}>
        <ChevronLeft size={16} />
      </button>
      <span>
        {page} / {pages}
      </span>
      <button aria-label="下一页" className="icon" disabled={page >= pages} onClick={() => go(page + 1)}>
        <ChevronRight size={16} />
      </button>
    </div>
  )
}

type PickAction = (edit: Edit) => void
function StockList({ rows, choose }: { rows: Row[]; choose: PickAction }) {
  const [query, search] = useState('')
  const [filter, select] = useState(0)
  const [current, go] = useState(1)
  const filters = [
    { label: '全部商品', matches: () => true },
    { label: '待补货', matches: (r: Row) => r.shortfall > 0 },
    { label: '可用为零', matches: (r: Row) => r.available === 0 },
    { label: '订单预占', matches: (r: Row) => r.reserved > 0 },
  ]
  if (!rows.length)
    return (
      <Nothing>
        暂无库存商品。
        <a className="link" href="#products">
          前往商品中心建档 <ArrowRight />
        </a>
      </Nothing>
    )
  const matches = rows
    .filter(filters[filter].matches)
    .filter((r) => (r.sku + ' ' + r.name).toLowerCase().includes(query.trim().toLowerCase()))
    .sort(
      (a, b) =>
        Number(b.shortfall > 0) - Number(a.shortfall > 0) ||
        Number(b.available === 0) - Number(a.available === 0)
    )
  const size = 12
  const pages = Math.max(1, Math.ceil(matches.length / size))
  const page = Math.min(pages, current)
  return (
    <div className="stock-list panel">
      <div className="toolbar">
        <div className="stock-filters">
          {filters.map(({ label, matches }, i) => (
            <button
              key={label}
              aria-pressed={filter === i}
              onClick={() => {
                select(i)
                go(1)
              }}
            >
              {label}
              <span>{rows.filter(matches).length}</span>
            </button>
          ))}
        </div>
        <label className="search">
          <Search size={16} />
          <input
            type="search"
            value={query}
            onChange={(e) => {
              search(e.target.value)
              go(1)
            }}
            aria-label="搜索商品或编码"
            placeholder="搜索商品或编码"
          />
        </label>
      </div>
      <table className="stock-table">
        <thead>
          <tr>
            <th>商品 / 单位</th>
            <th>在库</th>
            <th>预占</th>
            <th>可用</th>
            <th>安全库存</th>
            <th>建议补货</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          {matches.slice((page - 1) * size, page * size).map((row) => (
            <tr key={row.id}>
              <td>
                <a href={'#stock/' + row.id}>
                  <b>{row.name}</b>
                  <small>
                    {row.sku} · {row.unit}
                  </small>
                </a>
              </td>
              <td data-label="在库">{fmt(row.stock)}</td>
              <td data-label="预占">{fmt(row.reserved)}</td>
              <td data-label="可用">
                <strong className={!row.available ? 'stock-alert' : ''}>{fmt(row.available)}</strong>
              </td>
              <td data-label="安全库存">
                <button
                  className="stock-threshold"
                  aria-label={'设置安全库存 ' + row.sku}
                  onClick={() => choose({ row, action: 'threshold' })}
                >
                  {row.safety ? fmt(row.safety) : '设置'}
                </button>
              </td>
              <td data-label="建议补货">
                {row.shortfall ? (
                  <strong className="stock-alert">{fmt(row.shortfall)}</strong>
                ) : row.safety ? (
                  '充足'
                ) : (
                  '—'
                )}
              </td>
              <td>
                <div className="actions">
                  <button className="link" onClick={() => choose({ row, action: 'restock' })}>
                    入库
                  </button>
                  <button className="link" onClick={() => choose({ row, action: 'count' })}>
                    盘点
                  </button>
                  <a className="link" href={'#stock/' + row.id}>
                    流水
                    <ChevronRight />
                  </a>
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {!matches.length && (
        <Nothing>
          未找到匹配商品。
          <button
            className="link"
            onClick={() => {
              search('')
              select(0)
              go(1)
            }}
          >
            清除筛选
          </button>
        </Nothing>
      )}
      <Pager page={page} pages={pages} total={matches.length} go={go} />
    </div>
  )
}

function movementText(m: Movement) {
  const { before: b, after: a } = m
  if (m.action === 'threshold') return '安全库存 ' + fmt(b.safety) + ' → ' + fmt(a.safety) + ' ' + a.unit
  if (a.unit !== b.unit) return '在库 ' + fmt(b.stock) + ' ' + b.unit + ' → ' + fmt(a.stock) + ' ' + a.unit
  const changes = []
  if (b.stock !== a.stock || b.reserved === a.reserved)
    changes.push('在库 ' + fmt(b.stock) + ' → ' + fmt(a.stock))
  if (b.reserved !== a.reserved) changes.push('预占 ' + fmt(b.reserved) + ' → ' + fmt(a.reserved))
  return changes.join(' · ') + ' ' + a.unit
}

function StockHistory({
  data,
  choose,
  go,
}: {
  data: HistoryPage
  choose: PickAction
  go: (v: number) => void
}) {
  const { row, items, holds, total, page, pages } = data
  const baseline = items[items.length - 1]?.before ?? row
  return (
    <>
      <section className="panel stock-overview">
        <div className="stock-title">
          <div>
            <h2>{row.name}</h2>
            <small>
              {row.sku} · {row.unit}
            </small>
          </div>
          <div className="actions">
            <button className="btn" onClick={() => choose({ row, action: 'threshold' })}>
              设置安全库存
            </button>
            <button className="btn" onClick={() => choose({ row, action: 'count' })}>
              盘点库存
            </button>
            <button className="btn primary" onClick={() => choose({ row, action: 'restock' })}>
              <ArrowDownToLine />
              采购入库
            </button>
          </div>
        </div>
        <div className="stock-numbers">
          <div>
            <small>在库</small>
            <strong>{fmt(row.stock)}</strong>
          </div>
          <div>
            <small>订单预占</small>
            <strong>{fmt(row.reserved)}</strong>
          </div>
          <div>
            <small>可用</small>
            <strong>{fmt(row.available)}</strong>
          </div>
          <div>
            <small>安全库存</small>
            <strong>{row.safety ? fmt(row.safety) : '未设置'}</strong>
          </div>
          <div>
            <small>建议补货</small>
            <strong className={row.shortfall ? 'stock-alert' : ''}>
              {row.safety ? fmt(row.shortfall) : '—'}
            </strong>
          </div>
        </div>
        {holds.length > 0 && (
          <div className="stock-holds">
            预占明细{' '}
            {holds.map((h) => (
              <a key={h.orderId} href={'#orders/' + h.orderId}>
                {h.orderId} · {fmt(h.qty)} {row.unit}
              </a>
            ))}
          </div>
        )}
      </section>
      <section className="panel stock-history">
        <h2>库存流水</h2>
        {items.map((m) => (
          <div className="stock-movement" key={m.traceId}>
            <div>
              <b>{labels[m.action]}</b>
              <small>
                {dateTime(m.at)} · {m.actorName}
              </small>
            </div>
            <div>
              <strong>{movementText(m)}</strong>
              <small>
                {m.reason}
                {m.reference && ' · ' + m.reference}
              </small>
            </div>
            <div>
              {m.orderId && (
                <a className="link" href={'#orders/' + m.orderId}>
                  {m.orderId}
                </a>
              )}
              <RunLink id={m.traceId} />
            </div>
          </div>
        ))}
        {page === pages && (
          <div className="stock-baseline">
            <b>期初库存</b>　在库 {fmt(baseline.stock)} {baseline.unit} · 预占 {fmt(baseline.reserved)}{' '}
            {baseline.unit}
            <small>从首次记录前的库存开始核对，更早的变化无流水。</small>
          </div>
        )}
        <Pager page={page} pages={pages} total={total} go={go} />
      </section>
    </>
  )
}

function StockView({ s, reload, notify, id }: Props & { id?: string }) {
  const [page, go] = useState(1)
  const [result, show] = useState<Row[] | HistoryPage>()
  const [error, fail] = useState('')
  const [editing, choose] = useState<Edit>()
  const [serial, retry] = useState(0)
  const [loading, wait] = useState(false)
  useEffect(() => {
    const controller = new AbortController()
    const signal = controller.signal
    wait(true)
    fail('')
    api<Row[] | HistoryPage>(
      id ? 'stock/' + encodeURIComponent(id) + '?page=' + page : 'stock',
      undefined,
      undefined,
      signal
    )
      .then((data) => {
        if (!signal.aborted) show(data)
      })
      .catch((e) => {
        if (!signal.aborted) fail((e as Error).message)
      })
      .finally(() => {
        if (!signal.aborted) wait(false)
      })
    return () => controller.abort()
  }, [id, s.revision, serial, page])
  function refresh() {
    retry((x) => x + 1)
    void reload()
  }
  function done(text: string) {
    choose(undefined)
    notify(text)
    go(1)
    refresh()
  }
  return (
    <div className="stock-desk">
      <div className="heading">
        <div>
          <h1>{id ? '商品库存' : '库存管理'}</h1>
          <p>可用库存 = 在库量 − 预占量。可用库存低于安全库存时，建议补足差额。</p>
        </div>
        <div className="actions">
          <button className="icon" aria-label="刷新库存" disabled={loading} onClick={refresh}>
            <RefreshCw size={16} />
          </button>
          {id ? (
            <a className="btn" href="#stock">
              <ArrowLeft />
              返回库存
            </a>
          ) : (
            <a className="btn" href="#products">
              商品中心
              <ArrowRight />
            </a>
          )}
        </div>
      </div>
      {error ? (
        <div className="warning" role="alert">
          {error}{' '}
          <button className="link" onClick={refresh}>
            重试
          </button>
        </div>
      ) : !result ? (
        <Nothing>正在读取库存…</Nothing>
      ) : Array.isArray(result) ? (
        <StockList rows={result} choose={choose} />
      ) : (
        <StockHistory data={result} choose={choose} go={go} />
      )}
      {editing && <StockDialog edit={editing} close={() => choose(undefined)} done={done} />}
    </div>
  )
}

export default function Stock(props: Props & { id?: string }) {
  return <StockView key={props.id ?? ''} {...props} />
}
