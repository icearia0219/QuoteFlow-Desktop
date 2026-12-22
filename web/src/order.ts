import type { Order, Product } from './types'

export const availableStock = (p: Product) => p.stock - (p.reserved || 0)
// Keep cents exact even when many orders together exceed Number.MAX_SAFE_INTEGER.
export function yuan(fen: number | bigint, grouped = true) {
  const value = BigInt(fen)
  const whole = value / 100n
  const cents = String(value % 100n).padStart(2, '0')
  return (grouped ? '¥' + whole.toLocaleString('zh-CN') : String(whole)) + '.' + cents
}

export const balanceDue = (o: Order) => (o.status === 'cancelled' ? 0 : o.total - o.paid)
export const beforeShipping = (o: Order) => Math.max(0, (o.deposit || o.total) - o.paid)

export function stage(o: Order) {
  switch (o.status) {
    case 'cancelled':
      return '已取消'
    case 'completed':
      return '已完成'
    case 'shipped':
      return '待收尾款'
    case 'reserved':
      if (!beforeShipping(o)) return '待发货'
      return o.deposit ? '待收定金' : '待收全款'
  }
}

// Parse decimal strings directly so an amount like 0.29 never rounds down to 28 fen.
export function parseFen(input: string) {
  const match = /^(\d+)(?:\.(\d{1,2}))?$/.exec(input.trim())
  if (!match) return 0
  const value = Number(match[1] + (match[2] || '').padEnd(2, '0'))
  return Number.isSafeInteger(value) ? value : 0
}
