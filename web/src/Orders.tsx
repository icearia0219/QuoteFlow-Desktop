import { useState } from 'react'
import {
  ArrowLeft,
  ArrowRight,
  ChevronRight,
  PackageCheck,
  Plus,
  RefreshCw,
  Search,
  Truck,
} from 'lucide-react'
import type { Order, Quote, State } from './types'
import { customer, nav, Modal, Nothing, RunLink, StatusTag, type Props } from './shared'
import { availableStock, balanceDue, beforeShipping, stage, yuan } from './order'
import { OrderDialog, FulfillOrder } from './OrderActions'
import './orders.css'

function stamp(iso: string) {
  return new Date(iso).toLocaleString('sv-SE', { timeZone: 'Asia/Shanghai' }).slice(0, 16)
}

function OrderStage({ order }: { order: Order }) {
  return (
    <span className="order-stage" data-status={order.status}>
      <i />
      {stage(order)}
    </span>
  )
}

function SearchField({
  value,
  change,
  label,
}: {
  value: string
  change: (v: string) => void
  label: string
}) {
  return (
    <label className="search">
      <Search size={16} />
      <input
        type="search"
        aria-label={label}
        placeholder={label}
        value={value}
        onChange={(e) => change(e.target.value)}
      />
    </label>
  )
}

function QuotePicker({ s, choose }: { s: State; choose: (q: Quote) => void }) {
  const [text, search] = useState('')
  const existing = new Set(s.orders?.map((o) => o.quoteId))
  const options = s.quotes.filter((q) => (q.status === 'sent' || q.status === 'won') && !existing.has(q.id))
  const rows = options.filter((q) =>
    [q.id, q.title, q.clientName || customer(s, q.customerId)]
      .join(' ')
      .toLowerCase()
      .includes(text.trim().toLowerCase())
  )
  return (
    <div className="order-picker">
      {!!options.length && <SearchField label="搜索报价编号、名称或客户" value={text} change={search} />}
      <div>
        {rows.map((q) => (
          <button className="order-option" key={q.id} onClick={() => choose(q)}>
            <span>
              <b>{q.title}</b>
              <small>
                {q.id} · V{q.version} · {q.clientName || customer(s, q.customerId)}
              </small>
            </span>
            <span>
              <b>{yuan(q.total)}</b>
              <StatusTag q={q} />
            </span>
            <ChevronRight size={16} />
          </button>
        ))}
      </div>
      {!options.length ? (
        <Nothing>暂无可转单的报价。请先将报价标记为已发送或已成交。</Nothing>
      ) : (
        !rows.length && <Nothing>没有匹配的报价</Nothing>
      )}
    </div>
  )
}

function OrderList(props: Props) {
  const { s, reload } = props
  const orders = [...(s.orders || [])].sort((a, b) => b.createdAt.localeCompare(a.createdAt))
  const [query, search] = useState('')
  const [phase, filter] = useState('')
  const [page, go] = useState(1)
  const [choosing, choose] = useState(false)
  const [quote, select] = useState<Quote>()
  const remaining = orders.reduce((n, order) => n + BigInt(balanceDue(order)), 0n)
  const matches = orders.filter(
    (o) =>
      (!phase || stage(o) === phase) &&
      [
        o.id,
        o.quoteId,
        o.title,
        o.clientName || customer(s, o.customerId),
        o.tracking,
        ...(o.receipts || []).map((r) => r.reference),
      ]
        .join(' ')
        .toLowerCase()
        .includes(query.trim().toLowerCase())
  )
  const size = 12
  const pages = Math.max(1, Math.ceil(matches.length / size))
  const current = Math.min(page, pages)
  const picker = (
    <QuotePicker
      s={s}
      choose={(q) => {
        choose(false)
        select(q)
      }}
    />
  )
  return (
    <div className="orders">
      <div className="heading">
        <h1>订单履约</h1>
        <div className="actions">
          <button className="icon" aria-label="刷新订单" onClick={reload}>
            <RefreshCw size={16} />
          </button>
          {orders.length ? (
            <button className="btn primary" onClick={() => choose(true)}>
              <Plus />
              从报价转单
            </button>
          ) : (
            <a className="btn" href="#quotes">
              报价中心
              <ArrowRight />
            </a>
          )}
        </div>
      </div>
      {!orders.length ? (
        <section className="panel pad">
          <h2>
            <PackageCheck size={18} />
            从报价创建第一笔订单
          </h2>
          <p className="sub">
            选择已发送或已成交的报价，约定收款方式并预占库存。确认转单前可核对金额和可用量。
          </p>
          {picker}
        </section>
      ) : (
        <>
          <div className="order-summary">
            <div>
              <small>未收合计</small>
              <strong>{yuan(remaining)}</strong>
            </div>
            <div>
              <small>待发货</small>
              <strong>{orders.filter((o) => stage(o) === '待发货').length} 单</strong>
            </div>
            <div>
              <small>已发货待收尾款</small>
              <strong>{orders.filter((o) => o.status === 'shipped').length} 单</strong>
            </div>
          </div>
          <section className="panel listpanel">
            <div className="toolbar">
              <SearchField
                label="搜索订单、客户、报价或流水号"
                value={query}
                change={(v) => {
                  go(1)
                  search(v)
                }}
              />
              <select
                className="field compact"
                aria-label="订单进度"
                value={phase}
                onChange={(e) => {
                  go(1)
                  filter(e.target.value)
                }}
              >
                <option value="">全部进度</option>
                {['待收全款', '待收定金', '待发货', '待收尾款', '已完成', '已取消'].map((v) => (
                  <option key={v}>{v}</option>
                ))}
              </select>
            </div>
            <table className="order-table">
              <thead>
                <tr>
                  <th>订单 / 创建时间</th>
                  <th>客户 / 报价</th>
                  <th>进度</th>
                  <th>订单金额</th>
                  <th>未收金额</th>
                  <th aria-label="详情" />
                </tr>
              </thead>
              <tbody>
                {matches.slice((current - 1) * size, current * size).map((o) => (
                  <tr key={o.id} onClick={() => nav('orders/' + o.id)}>
                    <td>
                      <a href={'#orders/' + o.id}>
                        <b>{o.title}</b>
                        <small>
                          {o.id} · {stamp(o.createdAt)}
                        </small>
                      </a>
                    </td>
                    <td>
                      {o.clientName || customer(s, o.customerId)}
                      <small>
                        {o.quoteId} · V{o.quoteVersion}
                      </small>
                    </td>
                    <td>
                      <OrderStage order={o} />
                    </td>
                    <td data-label="订单金额">{yuan(o.total)}</td>
                    <td data-label="未收金额">
                      <b>{o.status === 'cancelled' ? '—' : yuan(balanceDue(o))}</b>
                    </td>
                    <td>
                      <ChevronRight size={15} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {!matches.length && (
              <Nothing>
                没有匹配的订单{' '}
                <button
                  className="link"
                  onClick={() => {
                    go(1)
                    search('')
                    filter('')
                  }}
                >
                  清除筛选
                </button>
              </Nothing>
            )}
            <div className="paging">
              <span>共 {matches.length} 笔</span>
              <button className="btn" disabled={current === 1} onClick={() => go(current - 1)}>
                上一页
              </button>
              {current} / {pages}
              <button className="btn" disabled={current === pages} onClick={() => go(current + 1)}>
                下一页
              </button>
            </div>
          </section>
        </>
      )}
      {choosing && (
        <Modal title="选择报价" close={() => choose(false)}>
          {picker}
        </Modal>
      )}
      {quote && (
        <OrderDialog {...props} target={{ action: 'create', quote }} close={() => select(undefined)} />
      )}
    </div>
  )
}

function progress(order: Order) {
  switch (order.status) {
    case 'cancelled':
      return '预占库存已释放。原报价保持成交，不能再次转单。'
    case 'completed':
      return '款项已收齐，商品已发货。'
    case 'shipped':
      return '商品已发货，请核对尾款到账情况。'
    case 'reserved': {
      const missing = beforeShipping(order)
      if (missing) return (order.deposit ? '定金' : '全款') + '还差 ' + yuan(missing) + '，收齐后可登记发货。'
      return order.paid === order.total
        ? '全款已收齐，可以登记发货。'
        : '定金已收齐，可以登记发货。余款可在发货后登记。'
    }
  }
}

function OrderDetail({ order, ...props }: Props & { order: Order }) {
  const { s } = props
  const products = new Map(s.products.map((p) => [p.id, p]))
  const cancelled = order.status === 'cancelled'
  const receipts = order.receipts || []
  return (
    <div className="orders order-detail">
      <div className="heading">
        <div className="titleline">
          <a className="icon" aria-label="返回订单履约" href="#orders">
            <ArrowLeft />
          </a>
          <h1>订单详情</h1>
          <OrderStage order={order} />
        </div>
        <FulfillOrder {...props} order={order} />
      </div>
      <section className="panel pad order-overview">
        <div className="order-context">
          <div>
            <h2>{order.title}</h2>
            <small>
              {order.id} · {order.clientName || customer(s, order.customerId)}
            </small>
          </div>
          {order.status !== 'cancelled' && order.paid < order.total && (
            <a className="link" href={'#receivables/' + order.id}>
              应收跟踪
              <ArrowRight />
            </a>
          )}
          <a className="link" href={'#quote/' + order.quoteId}>
            原报价 {order.quoteId} · V{order.quoteVersion}
            <ArrowRight />
          </a>
        </div>
        <div className="order-summary">
          <div>
            <small>订单金额</small>
            <strong>{yuan(order.total)}</strong>
          </div>
          <div>
            <small>累计到账</small>
            <strong>{yuan(order.paid)}</strong>
          </div>
          <div>
            <small>未收金额</small>
            <strong>{cancelled ? '—' : yuan(balanceDue(order))}</strong>
          </div>
        </div>
        <p>{progress(order)}</p>
      </section>
      <div className="order-columns">
        <div className="stack">
          <section className="panel pad">
            <h2>
              收款流水 <small>{receipts.length} 笔</small>
            </h2>
            <p className="sub">
              {order.deposit
                ? '约定定金 ' + yuan(order.deposit) + '，尾款 ' + yuan(order.total - order.deposit)
                : '全款后发货'}{' '}
              · 线下收款，人工核实到账
            </p>
            {receipts.map((r) => (
              <div className="order-receipt" key={r.reference}>
                <div>
                  <b>{yuan(r.amount)}</b>
                  <small>
                    {stamp(r.at)} · {r.actorName} 确认到账
                  </small>
                </div>
                <div>
                  凭证号 {r.reference}
                  <RunLink id={r.traceId} />
                </div>
              </div>
            ))}
            {!receipts.length && <Nothing>暂无收款记录</Nothing>}
          </section>
          <section className="panel pad">
            <h2>商品与库存</h2>
            <p className="sub">
              {order.status === 'reserved'
                ? '本单已预占以下数量，发货时扣减在库量。'
                : cancelled
                  ? '本单预占已释放。'
                  : '已按发货数量扣减在库量。'}
              可用量为当前在库量减去全部预占。
            </p>
            {order.items.map((item) => {
              const product = products.get(item.productId)
              return (
                <div className="order-item" key={item.productId}>
                  <div>
                    <b>{item.name}</b>
                    <small>
                      {item.sku} · {item.qty} {item.unit} × {yuan(item.price)}
                    </small>
                  </div>
                  <div>
                    <b>{yuan(item.qty * item.price)}</b>
                    <small>
                      {product
                        ? '在库 ' +
                          product.stock +
                          ' · 预占 ' +
                          (product.reserved || 0) +
                          ' · 可用 ' +
                          availableStock(product) +
                          ' ' +
                          product.unit
                        : '未找到对应商品'}
                    </small>
                  </div>
                </div>
              )
            })}
          </section>
        </div>
        <section className="panel pad">
          <h2>
            <Truck size={17} />
            履约记录
          </h2>
          <p className="sub">预计交货日　{order.delivery || '未约定'}</p>
          <div className="order-event">
            <b>转为订单，预占库存</b>
            <small>
              {stamp(order.createdAt)} · {order.creatorName}
            </small>
            <RunLink id={order.createTraceId} />
          </div>
          {order.shippedAt && (
            <div className="order-event">
              <b>已发货，扣减库存</b>
              <small>
                {stamp(order.shippedAt)} · {order.shipperName}
              </small>
              <p>运单或自提说明　{order.tracking}</p>
              <RunLink id={order.shipTraceId} />
            </div>
          )}
          {order.cancelledAt && (
            <div className="order-event">
              <b>已取消，释放库存</b>
              <small>
                {stamp(order.cancelledAt)} · {order.cancellerName}
              </small>
              <RunLink id={order.cancelTraceId} />
            </div>
          )}
          {order.status === 'reserved' && (
            <p className="sub">
              {order.paid ? '已有到账记录，无法取消订单。' : '未收款且未发货时，可取消订单并释放库存。'}
            </p>
          )}
        </section>
      </div>
    </div>
  )
}

export default function Orders({ id, ...props }: Props & { id?: string }) {
  if (!id) return <OrderList {...props} />
  const order = props.s.orders?.find((o) => o.id === id)
  return order ? (
    <OrderDetail {...props} order={order} />
  ) : (
    <Nothing>
      找不到这笔订单{' '}
      <button className="link" onClick={props.reload}>
        刷新
      </button>
      <a className="link" href="#orders">
        返回订单履约
      </a>
    </Nothing>
  )
}
