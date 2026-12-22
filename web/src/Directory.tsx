import { useEffect, useId, useRef, useState } from 'react'
import type { FormEvent, ReactNode, RefObject } from 'react'
import {
  Check,
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  Download,
  FileSpreadsheet,
  Package,
  Pencil,
  Plus,
  Search,
  Trash2,
  Upload,
  X,
} from 'lucide-react'
import type { State, Product, Customer } from './types'
import { request, requestError, downloadSheet } from './shared'
import { availableStock } from './order'
import './directory.css'
import { CustomerDirectory, type CustomerView } from './CustomerDirectory'

export type { CustomerView }

type Props = {
  page: 'customers' | 'products'
  data: State
  customerId?: string
  openMemory?: boolean
  view?: RefObject<CustomerView>
  onQuote: (id: string) => void
  onNew: (customerId: string) => void
  reload: () => Promise<void>
  notify: (text: string) => void
}
type Panel =
  { kind: 'customer'; value?: Customer } | { kind: 'product'; value?: Product } | { kind: 'import' }
type Save = { busy: boolean; save: (path: string, body: string | File, success: string) => Promise<void> }
const amount = (fen: number) =>
  '¥' + (fen / 100).toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })
const tiersText = (p: Product) => p.tiers.map((t) => t.min + p.unit + '起 ' + amount(t.price)).join(' · ')
const message = (err: unknown) => (err instanceof Error ? err.message : '操作失败，请重试')
const field = (form: FormData, key: string) => String(form.get(key) ?? '').trim()

const pageSize = 25

async function post(path: string, body: File | string, revision: number) {
  const response = await request(path, {
    method: 'POST',
    headers: {
      'Content-Type': typeof body === 'string' ? 'application/json' : 'application/octet-stream',
      'X-Workspace-Revision': String(revision),
    },
    body,
  })
  if (!response.ok) {
    const result = await response.json().catch(() => null)
    throw requestError(response, result?.error || '操作失败，请检查数据后重试')
  }
  return response
}

function Drawer({
  title,
  close,
  busy,
  children,
}: {
  title: string
  close: () => void
  busy: boolean
  children: ReactNode
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const label = useId()
  useEffect(() => {
    const el = dialog.current!
    el.showModal()
    return () => el.close()
  }, [])
  return (
    <dialog
      ref={dialog}
      className="qfd-drawer"
      aria-labelledby={label}
      onCancel={(e) => {
        e.preventDefault()
        if (!busy) close()
      }}
      onClick={(e) => {
        if (e.target === e.currentTarget && !busy) close()
      }}
    >
      <div className="qfd-paper">
        <header className="qfd-bar">
          <h2 id={label}>{title}</h2>
          <button className="qfd-icon" aria-label="关闭" disabled={busy} onClick={close}>
            <X size={19} />
          </button>
        </header>
        {children}
      </div>
    </dialog>
  )
}

function Issue({ error }: { error?: string }) {
  return error ? (
    <div className="qfd-error" role="alert">
      <CircleAlert size={16} />
      {error}
    </div>
  ) : null
}

function Submit({ busy, error, cancel }: { busy: boolean; error?: string; cancel: () => void }) {
  return (
    <footer className="qfd-foot">
      <Issue error={error} />
      <button type="button" className="qfd-btn" onClick={cancel} disabled={busy}>
        取消
      </button>
      <button className="qfd-btn qfd-primary" disabled={busy} type="submit">
        <Check size={16} />
        {busy ? '保存中…' : '保存'}
      </button>
    </footer>
  )
}

function CustomerForm({
  value,
  save,
  busy,
  cancel,
  markDirty,
}: Save & { value?: Customer; cancel: () => void; markDirty: () => void }) {
  const [error, setError] = useState('')
  const [contacts, setContacts] = useState(() =>
    (value?.contacts ?? []).map((contact, index) => ({ ...contact, index }))
  )
  const next = useRef(contacts.length)
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const form = new FormData(e.currentTarget)
    const customer: Customer = {
      id: value?.id ?? '',
      name: field(form, 'name'),
      contact: field(form, 'contact'),
      phone: field(form, 'phone'),
      email: field(form, 'email'),
      contacts: contacts.map(({ id, index }) => ({
        id,
        name: field(form, 'name' + index),
        role: field(form, 'role' + index),
        phone: field(form, 'phone' + index),
        email: field(form, 'email' + index),
      })),
      note: field(form, 'note'),
    }
    if (!customer.name) return setError('请填写客户名称')
    if (customer.contacts?.some((c) => !c.name && !c.phone && !c.email))
      return setError('其他联系人至少需要姓名、电话或邮箱其中一项')
    setError('')
    try {
      await save('customers', JSON.stringify(customer), value ? '客户资料已更新' : '客户已添加')
    } catch (err) {
      setError(message(err))
    }
  }
  return (
    <form onSubmit={submit} onChange={markDirty} className="qfd-form">
      <div className="qfd-body qfd-fields" inert={busy}>
        <label>
          客户名称
          <input
            name="name"
            required
            maxLength={100}
            defaultValue={value?.name}
            placeholder="公司或个人姓名"
          />
        </label>
        <div className="qfd-pair">
          <label>
            联系人
            <input name="contact" maxLength={60} defaultValue={value?.contact} placeholder="联系人姓名" />
          </label>
          <label>
            联系电话
            <input
              name="phone"
              type="tel"
              maxLength={40}
              defaultValue={value?.phone}
              placeholder="手机号或座机"
            />
          </label>
        </div>
        <label>
          邮箱
          <input
            name="email"
            type="email"
            maxLength={254}
            defaultValue={value?.email}
            placeholder="选填，如 lin@example.com"
          />
        </label>
        {contacts.map((c, i) => (
          <fieldset className="qfc-extra" key={c.index}>
            <legend>其他联系人 {i + 1}</legend>
            <div className="qfd-pair">
              <label>
                姓名
                <input name={'name' + c.index} maxLength={60} defaultValue={c.name} />
              </label>
              <label>
                职务或用途
                <input
                  name={'role' + c.index}
                  maxLength={40}
                  defaultValue={c.role}
                  placeholder="采购、财务或公共邮箱"
                />
              </label>
              <label>
                电话
                <input name={'phone' + c.index} type="tel" maxLength={40} defaultValue={c.phone} />
              </label>
              <label>
                邮箱
                <input name={'email' + c.index} type="email" maxLength={254} defaultValue={c.email} />
              </label>
            </div>
            <button
              className="qfd-link"
              type="button"
              aria-label={'移除其他联系人 ' + (i + 1)}
              onClick={() => {
                markDirty()
                setContacts(contacts.filter((other) => other.index !== c.index))
              }}
            >
              <Trash2 size={15} /> 移除
            </button>
          </fieldset>
        ))}
        {contacts.length < 30 && (
          <button
            className="qfd-link qfc-add"
            type="button"
            onClick={(event) => {
              markDirty()
              const index = next.current++
              const form = event.currentTarget.form
              setContacts([...contacts, { index, name: '', role: '', phone: '', email: '' }])
              requestAnimationFrame(() =>
                form?.querySelector<HTMLInputElement>('[name=name' + index + ']')?.focus()
              )
            }}
          >
            <Plus size={16} />
            添加联系人
          </button>
        )}
        <label>
          客户备注
          <textarea
            name="note"
            rows={5}
            maxLength={1000}
            defaultValue={value?.note}
            placeholder="常用规格、沟通偏好等"
          />
        </label>
      </div>
      <Submit busy={busy} error={error} cancel={cancel} />
    </form>
  )
}

function ProductForm({ value, save, busy, cancel }: Save & { value?: Product; cancel: () => void }) {
  const [error, setError] = useState('')
  const [tiers, setTiers] = useState(() =>
    (value?.tiers ?? [{ min: 1, price: 0 }]).map((t, id) => ({
      id,
      min: String(t.min),
      price: t.price ? (t.price / 100).toFixed(2) : '',
    }))
  )
  const next = useRef(tiers.length)
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const form = new FormData(e.currentTarget)
    const product: Product = {
      id: value?.id ?? '',
      name: field(form, 'name'),
      sku: field(form, 'sku'),
      unit: field(form, 'unit'),
      stock: Number(field(form, 'stock')),
      leadDays: Number(field(form, 'leadDays')),
      aliases: Array.from(
        new Set(
          field(form, 'aliases')
            .split(/[,，、;；\n]/)
            .map((a) => a.trim())
            .filter(Boolean)
        )
      ),
      tiers: tiers
        .map((t) => ({
          min: Number(field(form, 'min' + t.id)),
          price: Math.round(Number(field(form, 'price' + t.id)) * 100),
        }))
        .sort((a, b) => a.min - b.min),
    }
    if (!product.name || !product.sku || !product.unit) return setError('请填写商品名称、SKU 和单位')
    if (product.tiers.some((t, i, a) => i && t.min === a[i - 1].min)) return setError('每档起订量必须不同')
    setError('')
    try {
      await save('products', JSON.stringify(product), value ? '商品已更新' : '商品已添加')
    } catch (err) {
      setError(message(err))
    }
  }
  return (
    <form onSubmit={submit} className="qfd-form">
      <div className="qfd-body qfd-fields">
        <label>
          商品名称
          <input
            required
            name="name"
            maxLength={100}
            defaultValue={value?.name}
            placeholder="例如 中号牛皮纸袋"
          />
        </label>
        <div className="qfd-pair">
          <label>
            商品编码 SKU
            <input
              required
              name="sku"
              readOnly={!!value}
              maxLength={48}
              defaultValue={value?.sku}
              placeholder="例如 BAG-01"
            />
          </label>
          <label>
            单位
            <input required name="unit" maxLength={12} defaultValue={value?.unit ?? '个'} />
          </label>
        </div>
        <label>
          商品别名
          <input
            name="aliases"
            defaultValue={value?.aliases?.join('，')}
            placeholder="用逗号分隔，如 纸袋，手提袋"
          />
        </label>
        {!!value?.reserved && (
          <p className="qfd-muted">
            库存数量含已预占的 {value.reserved} {value.unit}，调整后不能低于预占量。
          </p>
        )}
        <div className="qfd-pair">
          <label>
            库存数量
            <input
              type="number"
              required
              min={value?.reserved || 0}
              max={1000000}
              name="stock"
              defaultValue={value?.stock ?? 0}
            />
          </label>
          <label>
            交期（天）
            <input
              type="number"
              required
              min={0}
              max={3650}
              name="leadDays"
              defaultValue={value?.leadDays ?? 0}
            />
          </label>
        </div>
        <section className="qfd-tiers">
          <h4>阶梯定价</h4>
          <div className="qfd-tier">
            <span>起订量</span>
            <span>单价（元）</span>
          </div>
          {tiers.map((t, i) => (
            <div className="qfd-tier" key={t.id}>
              <input
                type="number"
                aria-label={'第' + (i + 1) + '档起订量'}
                required
                min={i ? 2 : 1}
                max={1000000}
                readOnly={!i}
                name={'min' + t.id}
                defaultValue={t.min}
                placeholder="数量"
              />
              <input
                type="number"
                aria-label={'第' + (i + 1) + '档单价'}
                required
                min={0.01}
                max={1000000}
                step="0.01"
                name={'price' + t.id}
                defaultValue={t.price}
                placeholder="0.00"
              />
              {!!i && (
                <button
                  className="qfd-icon"
                  type="button"
                  aria-label={'移除第' + (i + 1) + '档'}
                  onClick={() => setTiers(tiers.filter((x) => x.id !== t.id))}
                >
                  <Trash2 size={15} />
                </button>
              )}
            </div>
          ))}
          <button
            type="button"
            className="qfd-link"
            onClick={() => setTiers([...tiers, { id: next.current++, min: '', price: '' }])}
          >
            <Plus size={15} />
            添加价格档位
          </button>
        </section>
      </div>
      <Submit busy={busy} error={error} cancel={cancel} />
    </form>
  )
}

function changes(old: Product, next: Product) {
  const fields = [
    ['商品名称', old.name, next.name],
    ['单位', old.unit, next.unit],
    ['别名', old.aliases?.join('、') || '无', next.aliases?.join('、') || '无'],
    ['报价', tiersText(old), tiersText(next)],
    ['库存', old.stock, next.stock],
    ['交期（天）', old.leadDays, next.leadDays],
  ]
  return fields.filter(([, a, b]) => a !== b).map(([k, a, b]) => k + '　' + a + ' → ' + b)
}

function ImportForm({
  products,
  revision,
  save,
  busy,
  cancel,
}: Save & { products: Product[]; revision: number; cancel: () => void }) {
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  const [batch, setBatch] = useState<{ file: File; products: Product[] }>()
  async function preview(file: File) {
    setError('')
    setBatch(undefined)
    if (!file.name.toLowerCase().endsWith('.xlsx') || file.size > 5 * 1024 * 1024)
      return setError('请选择 5 MB 以内的 .xlsx 文件')
    setLoading(true)
    try {
      const response = await post('catalog.xlsx?preview=1', file, revision)
      const result = await response.json()
      if (!result.products?.length) throw new Error('商品表中没有商品数据')
      setBatch({ file, products: result.products })
    } catch (err) {
      setError(message(err))
    } finally {
      setLoading(false)
    }
  }
  const indexed = new Map(products.map((p) => [p.sku.toLowerCase(), p]))
  const rows = (batch?.products || [])
    .map((p) => {
      const old = indexed.get(p.sku.toLowerCase())
      const diff = old ? changes(old, p) : [tiersText(p), '库存 ' + p.stock + ' · 交期 ' + p.leadDays + ' 天']
      return { p, fresh: !old, diff }
    })
    .filter((r) => r.diff.length)
  const additions = rows.filter((r) => r.fresh).length
  async function confirm() {
    if (!batch || !rows.length) return
    setError('')
    try {
      await save(
        'catalog.xlsx',
        batch.file,
        '已新增 ' + additions + ' 个商品，更新 ' + (rows.length - additions) + ' 个商品'
      )
    } catch (err) {
      setError(message(err))
    }
  }
  return (
    <>
      <div className="qfd-body">
        <p className="qfd-muted">
          请使用
          <a onClick={downloadSheet} href="/api/catalog.xlsx">
            当前商品表
          </a>
          的表头。相同 SKU 将更新原商品，表格中未列出的商品会保留。
        </p>
        <label className="qfd-upload">
          <FileSpreadsheet size={23} />
          <strong>{loading ? '正在读取…' : batch?.file.name || '选择 Excel 商品表'}</strong>
          <span>{batch ? '点击重新选择' : '首张工作表 · .xlsx · 最多 1,000 行 · 5 MB 以内'}</span>
          <input
            type="file"
            accept=".xlsx"
            disabled={busy || loading}
            onChange={(e) => {
              const file = e.target.files?.[0]
              if (file) void preview(file)
              e.target.value = ''
            }}
          />
        </label>
        {batch && (
          <>
            <h4 className="qfd-subtitle">预览变更</h4>
            <p className="qfd-muted">
              新增 {additions} 项 · 更新 {rows.length - additions} 项 · 未变动{' '}
              {batch.products.length - rows.length} 项
            </p>
            {rows.map(({ p, fresh, diff }) => (
              <div key={p.sku} className="qfd-change">
                <strong>
                  {fresh ? '新增' : '更新'}　{p.name} · {p.sku}
                </strong>
                {diff.map((line) => (
                  <small key={line}>{line}</small>
                ))}
              </div>
            ))}
          </>
        )}
      </div>
      <footer className="qfd-foot">
        <Issue error={error} />
        <button className="qfd-btn" disabled={busy} onClick={cancel}>
          取消
        </button>
        <button className="qfd-btn qfd-primary" disabled={busy || !rows.length} onClick={confirm}>
          {busy ? '导入中…' : '确认导入'}
        </button>
      </footer>
    </>
  )
}

function DirectoryPage({ page, data, customerId, openMemory, view, onQuote, onNew, reload, notify }: Props) {
  const changed = useRef(false)
  const [panel, setOpenPanel] = useState<(Panel & { revision: number }) | null>(null)
  // Bind the complete edit or preview to the version the user saw at open time.
  const setPanel = (next: Panel) => setOpenPanel({ ...next, revision: panel?.revision ?? data.revision })
  const [search, setSearch] = useState('')
  const [filter, setFilter] = useState('all')
  const [pageNumber, setPageNumber] = useState(1)
  const tableTop = useRef<HTMLDivElement>(null)
  const [busy, setBusy] = useState(false)
  const customerView = page === 'customers'
  const label = customerView ? '客户' : '商品'
  const q = search.trim().toLowerCase()
  const products = data.products.filter(
    (p) =>
      [p.name, p.sku, ...(p.aliases || [])].join(' ').toLowerCase().includes(q) &&
      (filter === 'all' || (filter === 'tiered' ? p.tiers.length > 1 : availableStock(p) === 0))
  )
  const count = products.length
  const pages = Math.max(1, Math.ceil(count / pageSize))
  const current = Math.min(pageNumber, pages)
  const start = (current - 1) * pageSize
  const jump = (next: number) => {
    setPageNumber(next)
    tableTop.current?.scrollIntoView({ block: 'start' })
  }
  const close = () => {
    changed.current = false
    setOpenPanel(null)
  }
  const dismiss = () => {
    if (!changed.current || window.confirm('放弃未保存的客户资料？')) close()
  }
  const save: Save['save'] = async (path, body, success) => {
    setBusy(true)
    try {
      await post(path, body, panel?.revision ?? data.revision)
      close()
      try {
        await reload()
        notify(success)
      } catch {
        notify(success + '，请刷新页面查看')
      }
    } finally {
      setBusy(false)
    }
  }
  const saveProps = { save, busy, cancel: close }
  const editProduct = (p: Product) => setPanel({ kind: 'product', value: p })
  const title = !panel ? '' : panel.kind === 'import' ? '导入商品表' : (panel.value ? '编辑' : '新增') + label
  return (
    <section className={customerView ? 'qfd-page qfc-shell' : 'qfd-page'}>
      {customerView ? (
        <CustomerDirectory
          data={data}
          customerId={customerId}
          openMemory={openMemory}
          view={view}
          onQuote={onQuote}
          onNew={onNew}
          onEdit={(value) => setPanel({ kind: 'customer', value })}
          reload={reload}
          notify={notify}
        />
      ) : (
        <>
          <div className="qfd-heading">
            <h1>商品中心</h1>
            <div className="qfd-tools">
              <a className="qfd-btn" onClick={downloadSheet} href="/api/catalog.xlsx">
                <Download size={16} />
                导出商品表
              </a>
              <button className="qfd-btn" onClick={() => setPanel({ kind: 'import' })}>
                <Upload size={16} />
                导入
              </button>
              <button className="qfd-btn qfd-primary" onClick={() => setPanel({ kind: 'product' })}>
                <Plus size={17} />
                新增{label}
              </button>
            </div>
          </div>
          <div className="qfd-list" ref={tableTop}>
            <div className="qfd-toolbar">
              <div className="qfd-search">
                <Search size={16} />
                <input
                  value={search}
                  onChange={(e) => {
                    setSearch(e.target.value)
                    setPageNumber(1)
                  }}
                  aria-label={'搜索' + label}
                  placeholder="搜索商品、SKU 或别名"
                />
                {search && (
                  <button
                    className="qfd-icon"
                    aria-label="清除搜索"
                    onClick={() => {
                      setSearch('')
                      setPageNumber(1)
                    }}
                  >
                    <X size={15} />
                  </button>
                )}
              </div>
              <select
                aria-label={'筛选' + label}
                value={filter}
                onChange={(e) => {
                  setFilter(e.target.value)
                  setPageNumber(1)
                }}
              >
                <option value="all">全部{label}</option>
                <option value="tiered">有阶梯价</option>
                <option value="empty">可用库存为零</option>
              </select>
              <span className="qfd-count" aria-live="polite">
                共 {count} 条
              </span>
            </div>
            <table className="qfd-table">
              <thead>
                <tr>
                  <th>商品 / 编码</th>
                  <th>基础单价</th>
                  <th>阶梯价</th>
                  <th>库存</th>
                  <th>交期</th>
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {products.slice(start, start + pageSize).map((p) => (
                  <tr key={p.id} onClick={() => editProduct(p)}>
                    <td>
                      <button className="qfd-main" onClick={() => editProduct(p)}>
                        <span className="qfd-monogram qfd-box">
                          <Package size={19} />
                        </span>
                        <span>
                          {p.name}
                          <small>{p.sku}</small>
                        </span>
                      </button>
                    </td>
                    <td data-label="基础单价">
                      <strong>{amount(p.tiers[0].price)}</strong>
                      <span className="qfd-muted"> / {p.unit}</span>
                    </td>
                    <td data-label="阶梯价">
                      {p.tiers.length < 2 ? (
                        '—'
                      ) : (
                        <div className="qfd-breaks">
                          {p.tiers.slice(1, 3).map((t) => (
                            <span key={t.min}>
                              {t.min}
                              {p.unit}起 <b>{amount(t.price)}</b>
                            </span>
                          ))}
                          {p.tiers.length > 3 && <span>另有 {p.tiers.length - 3} 档</span>}
                        </div>
                      )}
                    </td>
                    <td data-label="库存">
                      <a
                        href={'#stock/' + p.id}
                        title="查看库存流水"
                        className={availableStock(p) ? 'qfd-link' : 'qfd-out'}
                      >
                        可用 {availableStock(p).toLocaleString('zh-CN')} {p.unit}
                      </a>
                      <div className="qfd-muted">
                        在库 {p.stock.toLocaleString('zh-CN')} · 预占{' '}
                        {(p.reserved || 0).toLocaleString('zh-CN')}
                      </div>
                    </td>
                    <td data-label="交期">{p.leadDays === 0 ? '当天' : p.leadDays + ' 天'}</td>
                    <td>
                      <div className="qfd-actions">
                        <button className="qfd-link" onClick={() => editProduct(p)}>
                          <Pencil size={15} />
                          编辑
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {pages > 1 && (
              <div className="qfd-pagination">
                <span>
                  {start + 1}–{Math.min(count, start + pageSize)} / {count} 条
                </span>
                <button
                  type="button"
                  className="qfd-icon"
                  disabled={current === 1}
                  aria-label="上一页"
                  onClick={() => jump(current - 1)}
                >
                  <ChevronLeft size={17} />
                </button>
                <span aria-live="polite">
                  {current} / {pages}
                </span>
                <button
                  type="button"
                  className="qfd-icon"
                  disabled={current === pages}
                  aria-label="下一页"
                  onClick={() => jump(current + 1)}
                >
                  <ChevronRight size={17} />
                </button>
              </div>
            )}
            {!count && (
              <div className="qfd-empty">
                {q || filter !== 'all' ? (
                  <>
                    没有匹配的{label}
                    <button
                      className="qfd-link"
                      onClick={() => {
                        setSearch('')
                        setFilter('all')
                        setPageNumber(1)
                      }}
                    >
                      清除筛选
                    </button>
                  </>
                ) : (
                  '暂无' + label + '记录'
                )}
              </div>
            )}
          </div>
        </>
      )}
      {panel && (
        <Drawer title={title} close={dismiss} busy={busy}>
          {panel.kind === 'customer' && (
            <CustomerForm
              {...saveProps}
              value={panel.value}
              markDirty={() => {
                changed.current = true
              }}
              cancel={dismiss}
            />
          )}
          {panel.kind === 'product' && <ProductForm {...saveProps} value={panel.value} />}
          {panel.kind === 'import' && (
            <ImportForm {...saveProps} revision={panel.revision} products={data.products} />
          )}
        </Drawer>
      )}
    </section>
  )
}

export default function Directory(props: Props) {
  return <DirectoryPage key={props.page} {...props} />
}
