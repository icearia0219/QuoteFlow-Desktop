import { useState, useRef } from 'react'
import {
  ArrowUp,
  Square,
  Paperclip,
  ChevronDown,
  UserRound,
  FileText,
  SquarePen,
  FileSpreadsheet,
  CornerDownLeft,
  Plus,
} from 'lucide-react'
import type { Props } from './shared'
import { api, isOpen, downloadSheet } from './shared'
import { RecentInquiries, useAnalysis, type InquiryLaunch } from './Inquiries'
import { useModelPicker } from './ModelPicker'

export default function HomeComposer({
  s,
  reload,
  notify,
  open,
}: { open: (v: InquiryLaunch) => void } & Props) {
  const [text, set] = useState(''),
    [customer, pick] = useState(s.customers[0]?.id || ''),
    [target, select] = useState('')
  const [uploading, working] = useState(false)
  const [error, fail] = useState('')
  const { analyze, analyzing, paused, stop, clearPause } = useAnalysis(fail, reload)
  const busy = uploading || analyzing
  const { selector, route } = useModelPicker(s, reload, undefined, { busy })
  const file = useRef<HTMLInputElement>(null),
    box = useRef<HTMLTextAreaElement>(null)
  const available = s.quotes.filter((q) => q.customerId === customer && isOpen(q))
  const source = available.find((q) => q.id === target)
  function parse() {
    if (!text.trim() || busy || !customer) return
    analyze({ message: text, customerId: customer, current: source || null, route }, (res) =>
      open({ message: text, res, source, route })
    )
  }
  async function upload(f?: File) {
    if (!f || busy) return
    clearPause()
    working(true)
    fail('')
    try {
      const resp = await api<{ message: string }>('inquiry.xlsx', f)
      set(resp.message)
      notify('已读取询价表，请核对后提交')
    } catch (e) {
      fail((e as Error).message)
    } finally {
      working(false)
      if (file.current) file.current.value = ''
    }
  }
  const example = () => {
    clearPause()
    const q = s.quotes.find((q) => q.id === 'QT-1026' && isOpen(q) && q.version === 1)
    if (q) {
      pick(q.customerId)
      select(q.id)
      set('纸袋改成300个吧，盒子先不要了，价格还是按原单价算吧。另外这周不用催我，下周三我联系你。')
    } else {
      select('')
      set('牛皮纸袋500个，白色礼品盒200个，下周五交货。')
    }
    box.current?.focus()
  }
  return (
    <section className="entrypoint">
      <h1>今天想给谁报价？</h1>
      <div className="promptbox">
        <textarea
          ref={box}
          value={text}
          disabled={busy}
          onKeyDown={(e) => {
            if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') parse()
          }}
          onChange={(e) => {
            set(e.target.value)
            clearPause()
          }}
          placeholder="粘贴客户消息，或描述需要报价的商品、数量与交期…"
          aria-label="客户询价"
        />
        <div className="prompttools">
          <input hidden type="file" ref={file} accept=".xlsx" onChange={(e) => upload(e.target.files?.[0])} />
          <button
            className="attach"
            aria-label="上传 Excel"
            title="上传 Excel 询价表"
            onClick={() => file.current?.click()}
            disabled={busy}
          >
            <Paperclip size={18} />
          </button>
          <span className="divider" />
          <label>
            <UserRound size={15} />
            <span>{s.customers.find((c) => c.id === customer)?.name || '选择客户'}</span>
            <ChevronDown size={13} />
            <select
              aria-label="客户"
              disabled={busy}
              value={customer}
              onChange={(e) => {
                pick(e.target.value)
                select('')
              }}
            >
              {s.customers.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </label>
          <label>
            <FileText size={15} />
            <span>{source ? source.id : '新建报价'}</span>
            <ChevronDown size={13} />
            <select
              aria-label="关联报价"
              disabled={busy}
              value={source?.id || ''}
              onChange={(e) => select(e.target.value)}
            >
              <option value="">新建报价</option>
              {available.map((q) => (
                <option key={q.id} value={q.id}>
                  {q.id} · {q.title}
                </option>
              ))}
            </select>
          </label>
          <div className="grow" />
          {busy ? <small>{analyzing ? '解析中…' : '读取中…'}</small> : selector}
          {analyzing ? (
            <button className="send stop-analysis" onClick={stop} aria-label="停止解析" title="停止解析">
              <Square size={14} fill="currentColor" />
            </button>
          ) : (
            <button
              className="send"
              onClick={parse}
              title="解析询价 · Ctrl + Enter"
              aria-label="解析询价"
              disabled={!text.trim() || busy || !customer}
            >
              <ArrowUp size={19} />
            </button>
          )}
        </div>
      </div>
      {error && <div className="warning">{error}</div>}
      <div className="promptshort">
        {!s.customers.length && (
          <a href="#customers">
            <Plus />
            添加客户
          </a>
        )}
        {!s.products.length && (
          <a href="#products">
            <Plus />
            添加商品
          </a>
        )}
        {s.demo && (
          <button disabled={busy} onClick={example}>
            <CornerDownLeft />
            填入示例
          </button>
        )}
        <a onClick={downloadSheet} href="/api/inquiry.xlsx">
          <FileSpreadsheet />
          询价模板
        </a>
        <a href="#manual">
          <SquarePen />
          手动报价
        </a>
      </div>
      <RecentInquiries s={s} open={open} disabled={busy} paused={paused} dirty={!!text.trim()} />
    </section>
  )
}
