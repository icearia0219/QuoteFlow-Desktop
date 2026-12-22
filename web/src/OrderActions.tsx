import { useEffect, useRef, useState } from 'react'
import { ArrowRight, Banknote, PackageCheck, Truck } from 'lucide-react'
import { api, ApiError, customer, Modal, nav, type Props } from './shared'
import { availableStock, balanceDue, beforeShipping, parseFen, yuan } from './order'
import type { Order, Quote, State } from './types'

type Action = { action: 'create'; quote: Quote } | { action: 'receive' | 'ship' | 'cancel'; order: Order }
const titles = { create: '转为订单', receive: '登记收款', ship: '登记发货', cancel: '取消订单' }
const confirmations = {
  create: '确认转为订单',
  receive: '确认到账',
  ship: '确认发货',
  cancel: '确认取消并释放库存',
}
const notices = {
  create: '已转为订单并预占库存',
  receive: '已登记收款',
  ship: '已登记发货并扣减库存',
  cancel: '已取消订单并释放库存',
}

function inventory(s: State, q: Quote) {
  const products = new Map(s.products.map((p) => [p.id, p]))
  return q.items.map((item) => {
    const p = products.get(item.productId)
    const available = p && p.unit === item.unit && p.sku === item.sku ? availableStock(p) : undefined
    return { item, available }
  })
}

export function ConvertOrder({ q, ...props }: Props & { q: Quote }) {
  const [quote, select] = useState<Quote>()
  const linked = props.s.orders?.find((o) => o.quoteId === q.id)
  if (linked)
    return (
      <a className="btn primary" href={'#orders/' + linked.id}>
        查看订单
        <ArrowRight />
      </a>
    )
  return (
    <>
      <button className="btn primary" onClick={() => select(q)}>
        <PackageCheck />
        转为订单
      </button>
      {quote && (
        <OrderDialog {...props} target={{ action: 'create', quote }} close={() => select(undefined)} />
      )}
    </>
  )
}

export function FulfillOrder({ order, ...props }: Props & { order: Order }) {
  const [target, select] = useState<Action>()
  const reserved = order.status === 'reserved'
  const canShip = reserved && beforeShipping(order) === 0
  return (
    <>
      <div className="actions">
        {reserved && !order.paid && (
          <button className="btn" onClick={() => select({ action: 'cancel', order })}>
            取消订单
          </button>
        )}
        {balanceDue(order) > 0 && (
          <button
            className={canShip ? 'btn' : 'btn primary'}
            onClick={() => select({ action: 'receive', order })}
          >
            <Banknote />
            登记收款
          </button>
        )}
        {reserved && (
          <button
            className={canShip ? 'btn primary' : 'btn'}
            disabled={!canShip}
            onClick={() => select({ action: 'ship', order })}
          >
            <Truck />
            登记发货
          </button>
        )}
      </div>
      {target && <OrderDialog {...props} target={target} close={() => select(undefined)} />}
    </>
  )
}

export function OrderDialog({
  s,
  reload,
  notify,
  close,
  target,
}: Props & { close: () => void; target: Action }) {
  const [deposit, split] = useState(false)
  const [amount, setAmount] = useState('')
  const [reference, setReference] = useState('')
  const [confirmed, check] = useState(false)
  const [error, fail] = useState('')
  const [blocked, block] = useState(false)
  const [busy, setBusy] = useState(false)
  const active = useRef(true)
  const sending = useRef(false)
  useEffect(() => {
    active.current = true
    return () => {
      active.current = false
    }
  }, [])

  // The modal keeps the revision the user inspected, even after a background state refresh.
  const { action } = target
  const source = target.action === 'create' ? target.quote : target.order
  const stale =
    target.action === 'create'
      ? s.quotes.find((q) => q.id === source.id)?.revision !== source.revision ||
        s.orders?.some((o) => o.quoteId === source.id)
      : s.orders?.find((o) => o.id === source.id)?.revision !== source.revision
  const unavailable = blocked || stale
  const rows = target.action === 'create' ? inventory(s, target.quote) : []
  const shortage = rows.some(({ item, available }) => available === undefined || item.qty > available)
  const fen = parseFen(amount)
  const label = reference.trim()
  const invalidDeposit = deposit && (!fen || fen >= source.total)
  const due = target.action === 'create' ? source.total : balanceDue(target.order)
  const invalidAmount = !fen || fen > due
  const invalid =
    target.action === 'create'
      ? invalidDeposit || shortage || !rows.length
      : target.action === 'receive'
        ? invalidAmount || !label || !confirmed
        : target.action === 'ship'
          ? !label
          : false
  const threshold = target.action === 'create' ? 0 : beforeShipping(target.order)

  async function submit() {
    if (sending.current || unavailable || invalid) return
    sending.current = true
    const from = location.hash
    setBusy(true)
    fail('')
    const payload =
      target.action === 'create'
        ? {
            action,
            quoteId: target.quote.id,
            customerId: target.quote.customerId,
            quoteVersion: target.quote.version,
            quoteRevision: target.quote.revision,
            deposit: deposit ? fen : 0,
          }
        : {
            action,
            orderId: target.order.id,
            revision: target.order.revision,
            ...(action === 'receive'
              ? { amount: fen, reference: label }
              : action === 'ship'
                ? { tracking: label }
                : {}),
          }
    try {
      const order = await api<Order>('orders', payload)
      const here = active.current && location.hash === from
      await reload()
      if (!here || location.hash !== from) return
      close()
      notify(notices[action])
      // Refreshing the quote remounts its detail view, so use the original route to guard this transition.
      if (action === 'create') nav('orders/' + order.id)
    } catch (e) {
      const rejected = e instanceof ApiError && e.status >= 400 && e.status < 500
      const refresh = !rejected || e.status === 409 || e.status === 404
      block(refresh)
      fail((rejected ? '' : '无法确认提交结果。请刷新核对，避免重复登记。') + (e as Error).message)
      if (action === 'receive') check(false)
    } finally {
      sending.current = false
      setBusy(false)
    }
  }

  return (
    <Modal
      title={titles[action]}
      close={() => {
        if (!busy) close()
      }}
    >
      <div className="order-dialog">
        <div className="order-context">
          <div>
            <b>{source.clientName || customer(s, source.customerId)}</b>
            <small>
              {source.id}
              {target.action === 'create' && ' · V' + target.quote.version} · {source.title}
            </small>
          </div>
          <strong>{yuan(source.total)}</strong>
        </div>
        <fieldset
          disabled={busy || unavailable}
          onChange={() => {
            if (!unavailable) fail('')
          }}
        >
          {target.action === 'create' && (
            <>
              <div className="order-terms" role="radiogroup" aria-label="收款方式">
                <label>
                  <input type="radio" name="terms" checked={!deposit} onChange={() => split(false)} />
                  全款后发货
                </label>
                <label>
                  <input type="radio" name="terms" checked={deposit} onChange={() => split(true)} />
                  定金后发货
                </label>
              </div>
              {deposit && (
                <>
                  <label>
                    定金金额（元）
                    <input
                      className="field"
                      inputMode="decimal"
                      value={amount}
                      onChange={(e) => setAmount(e.target.value)}
                      placeholder="输入约定金额，最多两位小数"
                      maxLength={18}
                    />
                  </label>
                  {invalidDeposit && amount && (
                    <p className="order-problem">请填写小于订单总额的正数，最多两位小数。</p>
                  )}
                  {!invalidDeposit && (
                    <p>
                      发货前至少收 {yuan(fen)}，余款 {yuan(due - fen)} 可在发货后收取。
                    </p>
                  )}
                </>
              )}
              <h3>库存预占</h3>
              <div className="order-reserve">
                {rows.map(({ item, available }) => (
                  <div key={item.productId}>
                    <span>
                      {item.name}
                      <small>
                        {item.sku} · 本次预占 {item.qty} {item.unit}
                      </small>
                    </span>
                    {available === undefined ? (
                      <span className="order-problem">请核对商品与单位</span>
                    ) : (
                      <span>
                        可用 {available} {item.unit}
                        <small className={available < item.qty ? 'order-problem' : ''}>
                          {available < item.qty
                            ? '缺少 ' + (item.qty - available)
                            : '预占后剩余 ' + (available - item.qty)}{' '}
                          {item.unit}
                        </small>
                      </span>
                    )}
                  </div>
                ))}
              </div>
              {shortage && (
                <div className="warning" role="alert">
                  可用库存不足或商品已变更，请先在商品中心核对。
                </div>
              )}
              <p>确认后锁定报价并标记成交，停止跟进。预占会减少可用库存，登记发货时才扣减在库量。</p>
            </>
          )}
          {target.action === 'receive' && (
            <>
              <p>
                已收 {yuan(target.order.paid)}，未收 {yuan(due)}。
                {target.order.deposit > 0 && threshold > 0 && '定金还差 ' + yuan(threshold) + '。'}
                请核实实际到账后逐笔录入。系统不会扣款或自动核对银行流水。
              </p>
              <label>
                本次到账金额（元）
                <input
                  className="field"
                  inputMode="decimal"
                  value={amount}
                  maxLength={18}
                  placeholder="最多两位小数"
                  onChange={(e) => {
                    setAmount(e.target.value)
                    check(false)
                  }}
                />
              </label>
              <div className="actions order-fill">
                {threshold > 0 && threshold < due && (
                  <button
                    className="link"
                    onClick={() => {
                      setAmount(yuan(threshold, false))
                      check(false)
                    }}
                  >
                    补足定金 {yuan(threshold)}
                  </button>
                )}
                <button
                  className="link"
                  onClick={() => {
                    setAmount(yuan(due, false))
                    check(false)
                  }}
                >
                  填入剩余应收 {yuan(due)}
                </button>
              </div>
              {invalidAmount && amount && (
                <p className="order-problem">金额须大于零且不超过未收金额，最多两位小数。</p>
              )}
              <label>
                收款凭证号
                <input
                  className="field"
                  value={reference}
                  maxLength={80}
                  placeholder="银行流水号或内部收据编号，工作区内唯一"
                  onChange={(e) => {
                    setReference(e.target.value)
                    check(false)
                  }}
                />
              </label>
              <label className="inline">
                <input
                  type="checkbox"
                  checked={confirmed}
                  onChange={(e) => check(e.target.checked)}
                  disabled={invalidAmount || !label}
                />
                已核对到账金额和凭证，确认实际到账
              </label>
              <p>
                登记后不可撤销，订单将无法取消。
                {!invalidAmount && '本次登记后未收 ' + yuan(due - fen) + '。'}
              </p>
            </>
          )}
          {target.action === 'ship' && (
            <>
              <p>请在线下发货或交付后登记。确认后整单扣减在库量并解除对应预占，无法撤销。</p>
              <p>
                已收 {yuan(target.order.paid)}。
                {due ? '发货后仍需收取尾款 ' + yuan(due) + '。' : '全部款项已收齐。'}
              </p>
              <label>
                运单号或自提说明
                <input
                  className="field"
                  value={reference}
                  maxLength={80}
                  onChange={(e) => setReference(e.target.value)}
                  placeholder="填写运单号或自提交付记录"
                />
              </label>
            </>
          )}
          {target.action === 'cancel' && (
            <p>取消后会释放本单全部预占库存。原报价仍为已成交，无法再次转为订单。此操作无法撤销。</p>
          )}
        </fieldset>
        {(error || stale) && (
          <div className="warning" role="alert">
            {error || '记录已更新，请刷新核对后重新操作。'}
          </div>
        )}
        <div className="end">
          <button className="btn" disabled={busy} onClick={close}>
            {action === 'cancel' ? '保留订单' : '取消'}
          </button>
          {unavailable ? (
            <button
              className="btn primary"
              disabled={busy}
              onClick={() => {
                close()
                void reload()
              }}
            >
              刷新核对
            </button>
          ) : (
            <button className="btn primary" disabled={busy || invalid} onClick={submit}>
              {busy ? '正在提交…' : confirmations[action]}
            </button>
          )}
        </div>
      </div>
    </Modal>
  )
}
