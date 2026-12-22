import { useState, useRef, useEffect, useCallback } from 'react'
import {
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  ChevronDown,
  Copy,
  Download,
  FileSpreadsheet,
  History,
  MessageSquareText,
  Paperclip,
  Save,
  Sparkles,
  Square,
  Trash2,
  TriangleAlert,
} from 'lucide-react'
import {
  api,
  ApiError,
  customer,
  useQuoteLabels,
  money,
  priceFor,
  nav,
  Trace,
  Nothing,
  isOpen,
  RunLink,
  downloadSheet,
} from './shared'
import { prepareReprice, RecentInquiries, useAnalysis, type InquiryLaunch } from './Inquiries'
import { useModelPicker } from './ModelPicker'
import type { Props } from './shared'
import type { Quote, Result, Item, PriceLookup } from './types'
import { availableStock } from './order'
import { QuoteOptions } from './QuoteOptions'
import './price-review.css'

function PriceReview({ lookups }: { lookups: PriceLookup[] }) {
  const labels = useQuoteLabels()
  return (
    <section className="price-review" aria-label="价格核对">
      <header>
        <History size={15} />
        <h3>价格核对</h3>
        <small>仅供内部参考</small>
      </header>
      {lookups.map(({ sku, name, date, unit, status, price, sources }) => (
        <div className="price-review-item" key={sku + date}>
          <div className="price-review-row">
            <b>{name}</b>
            <time dateTime={date}>{date}</time>
          </div>
          {status === 'matched' ? (
            <p>
              当日报价{' '}
              <strong>
                {money(price, true)} / {unit}
              </strong>
            </p>
          ) : status === 'conflict' ? (
            <p>当天有多个单价，请在报价草稿中核对。</p>
          ) : (
            <p>未查到当天报价。{sources?.length ? '以下价格仅供参考，未自动套用。' : '请核实本次单价。'}</p>
          )}
          {sources?.map((source) => (
            <div key={source.id + ':' + source.version} className="price-review-row price-review-source">
              <span>
                {status === 'missing' && <time dateTime={source.date}>{source.date} · </time>}
                {source.id} · V{source.version} · {labels[source.status]}
                {' · '}
                <span className="price-basis">{source.basis === 'sent' ? '按标记发送日' : '按报价日'}</span>
              </span>
              {status !== 'matched' && (
                <b>
                  {money(source.price, true)} / {unit}
                </b>
              )}
            </div>
          ))}
        </div>
      ))}
    </section>
  )
}

function blank(customerId: string, date: string): Quote {
  return {
    id: '',
    customerId,
    title: '',
    date,
    followUp: '',
    delivery: '',
    status: 'draft',
    version: 1,
    items: [],
    warnings: [],
    questions: [],
    total: 0,
    note: '',
    revision: 0,
  }
}
// Manual edits leave the analysis snapshot intact. Derive freshness from the
// displayed quote so restoring the original values restores the suggestion.
function replyMatches(analysis: Quote, shown: Quote) {
  const expected = analysis.items ?? []
  const actual = shown.items ?? []
  const pending = analysis.questions ?? []
  const outstanding = shown.questions ?? []
  return (
    analysis.customerId === shown.customerId &&
    analysis.delivery === shown.delivery &&
    (analysis.followUp || '') === (shown.followUp || '') &&
    !!analysis.awaitCustomer === !!shown.awaitCustomer &&
    analysis.note === shown.note &&
    (analysis.terms || '') === (shown.terms || '') &&
    pending.length === outstanding.length &&
    pending.every((question, i) => question === outstanding[i]) &&
    expected.length === actual.length &&
    expected.every((row, i) => {
      const item = actual[i]
      return (
        row.productId === item.productId &&
        row.qty === item.qty &&
        row.price === item.price &&
        row.unit === item.unit
      )
    })
  )
}
export function Diff({ before, after }: { before: Quote; after: Quote }) {
  const fmt = (v: Item) => v.qty + v.unit + ' × ' + money(v.price, true)
  const changed: string[] = []
  for (const old of before.items) {
    const item = after.items.find((v) => v.productId === old.productId)
    if (!item) changed.push(old.name + '　' + fmt(old) + ' → 已移除')
    else if (fmt(old) !== fmt(item)) changed.push(item.name + '　' + fmt(old) + ' → ' + fmt(item))
  }
  for (const line of after.items)
    if (!before.items.some((v) => v.productId === line.productId))
      changed.push('新增 ' + line.name + '　' + fmt(line))
  if (before.followUp !== after.followUp)
    changed.push('跟进日　' + (before.followUp || '未设置') + ' → ' + (after.followUp || '取消'))
  if (!!before.awaitCustomer !== !!after.awaitCustomer)
    changed.push(after.awaitCustomer ? '等待客户主动联系，仅作内部提醒' : '取消等待客户主动联系')
  if (before.delivery !== after.delivery)
    changed.push('交货日　' + (before.delivery || '未设置') + ' → ' + (after.delivery || '取消'))
  if (before.issuer !== after.issuer || before.terms !== after.terms) changed.push('报价方或对外说明已变更')
  if (before.note !== after.note) changed.push('备注已变更')
  if (!changed.length) return null
  return (
    <div className="diff">
      <b>
        与 V{before.version} 比较　{money(before.total)} → {money(after.total)}
      </b>
      {changed.map((str, i) => (
        <div key={i}>{str}</div>
      ))}
    </div>
  )
}
export default function Editor({
  s,
  manual,
  original,
  initCustomer,
  notify,
  reload,
  handoff,
  openInquiry,
  returnTo,
}: Props & {
  handoff?: InquiryLaunch
  openInquiry: (value: InquiryLaunch) => void
  manual: boolean
  original?: Quote
  initCustomer?: string
  returnTo?: string
}) {
  const repriceInput = handoff && !handoff.res ? handoff : undefined
  const launched = handoff?.res
  const source = original || handoff?.source
  const justPreview = launched?.mode === 'simulate' || launched?.mode === 'followup'
  const [base, setBase] = useState(source)
  const [q, update] = useState<Quote>(
    (!justPreview && !launched?.comparison && launched?.draft) ||
      source ||
      blank(
        initCustomer || repriceInput?.customerId || launched?.draft.customerId || s.customers[0]?.id || '',
        s.today
      )
  )
  const [res, result] = useState<Result | undefined>(launched),
    [preview, show] = useState<Quote | undefined>(justPreview ? launched?.draft : undefined)
  const [text, set] = useState(repriceInput?.message || ''),
    [thread, history] = useState<string[]>(
      handoff?.res ? (handoff.thread?.length ? handoff.thread : [handoff.message]) : []
    ),
    [error, fail] = useState(''),
    [edited, markEdited] = useState(false),
    [comparisonClosed, closeComparison] = useState(false),
    [reprice, requirePrice] = useState(!!repriceInput),
    [expired, expire] = useState(''),
    [writing, working] = useState(false)
  const invalidate = useCallback((reason: string) => expire((previous) => previous || reason), [])
  const { analyze: runAnalysis, analyzing, paused, stop, clearPause } = useAnalysis(fail, reload, invalidate)
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])
  const busy = writing || analyzing
  const dirty = edited || !!text.trim() || !!thread.length
  const restored = handoff?.res && handoff.restored && res === launched
  const activeId = handoff?.res && handoff.reviewed && res === launched ? undefined : res?.traceId
  const file = useRef<HTMLInputElement>(null)
  const display = preview || q
  const comparison = !comparisonClosed ? res?.comparison : undefined
  const originMessage = res?.messageId ? s.messages?.find((m) => m.id === res.messageId) : undefined
  const freshReply =
    !!res &&
    !comparisonClosed &&
    !expired &&
    !text.trim() &&
    (!!comparison || replyMatches(res.draft, display))
  const locked = busy || !!preview
  const fromDesk = handoff?.res && handoff.deskRoom
  const patch = (value: Partial<Quote>) => {
    markEdited(true)
    update({ ...q, ...value })
  }
  const items = display.items || []
  const total = items.reduce((sum, x) => sum + x.qty * x.price, 0)
  const risks = items.flatMap((x) => {
    const p = s.products.find((p) => p.id === x.productId)!
    const messages = []
    if (x.price < x.standard)
      messages.push(x.name + ' 单价低于阶梯价，需确认让利 ' + money((x.standard - x.price) * x.qty, true))
    if (p && availableStock(p) < x.qty)
      messages.push(x.name + ' 库存不足，当前可用 ' + availableStock(p) + p.unit)
    if (p && display.delivery && (+new Date(display.delivery) - +new Date(s.today)) / 86400000 < p.leadDays)
      messages.push(x.name + ' 常规交期为 ' + p.leadDays + ' 天，请确认能否按时交货')
    return messages
  })
  const changeContext = (customerId: string, source?: Quote) => {
    if (dirty && !confirm('切换后会放弃尚未保存的报价内容，确定继续？')) return
    clearPause()
    markEdited(false)
    closeComparison(false)
    requirePrice(false)
    expire('')
    setBase(source)
    update(source || blank(customerId, s.today))
    result(undefined)
    history([])
    show(undefined)
    fail('')
    set('')
  }
  const { route, selector } = useModelPicker(s, reload, handoff?.res ? handoff.route : undefined, {
    busy: locked,
  })
  function analyze() {
    if (!text.trim() || locked || expired) return
    const current =
      base || q.items.length || q.questions.length || q.title || res?.comparison
        ? { ...q, title: q.title || '商品询价', total }
        : null
    runAnalysis(
      {
        customerId: q.customerId,
        message: text.trim(),
        current,
        sourceTraceId: activeId,
        route: originMessage?.channel === 'wechat_lab' ? { mode: 'local' } : route,
      },
      (next) => {
        requirePrice(false)
        expire('')
        result(next)
        closeComparison(false)
        history((t) => [...t, text.trim()])
        set('')
        next.draft.issuer = q.issuer ?? (s.demo ? '青禾包装' : '')
        next.draft.terms = q.terms || ''
        if (next.comparison) return
        if (next.mode === 'simulate' || (next.mode === 'followup' && base?.id)) {
          show(next.draft)
        } else
          update({
            ...next.draft,
            items: next.draft.items || [],
            questions: next.draft.questions || [],
            warnings: next.draft.warnings || [],
          })
      }
    )
  }
  async function restartPricing(fresh: boolean) {
    if (busy) return
    if (edited && !confirm('重新询价会放弃当前手动修改，并保留未解析的输入。确定继续？')) return
    const from = location.hash
    working(true)
    fail('')
    try {
      const message = text.trim() ? text : fresh ? '' : thread.at(-1) || ''
      const launch = await prepareReprice({
        customerId: q.customerId,
        quoteId: fresh ? undefined : base?.id,
        message,
      })
      if (mounted.current && location.hash === from) openInquiry(launch)
    } catch (e) {
      fail((e as Error).message)
    } finally {
      working(false)
    }
  }
  async function save() {
    if (busy || expired || reprice || comparison || (preview && res?.mode !== 'followup')) return
    const from = location.hash
    working(true)
    fail('')
    try {
      const updated = await api<Quote>('quotes', {
        action: preview ? 'followup' : 'save',
        quote: {
          ...display,
          issuer: display.issuer ?? (s.demo ? '青禾包装' : ''),
        },
        message: thread.join('\n'),
        sourceTraceId: res?.traceId,
      })
      await reload()
      if (!mounted.current || location.hash !== from) return
      nav('quote/' + updated.id)
      notify(preview ? '跟进日期已更新' : '已保存草稿 · V' + updated.version)
    } catch (e) {
      if (!manual && e instanceof ApiError && e.status === 409) {
        invalidate(e.message)
        void reload()
      } else fail((e as Error).message)
    } finally {
      working(false)
    }
  }
  function add(id: string) {
    const p = s.products.find((x) => x.id === id)
    if (!p) return
    const price = priceFor(p, 1)
    patch({
      title: q.title || p.name + '报价',
      items: [
        ...items,
        {
          productId: id,
          qty: 1,
          sku: p.sku,
          name: p.name,
          unit: p.unit,
          price,
          standard: price,
          evidence: '手动添加',
        },
      ],
    })
  }
  function edit(i: number, values: Partial<Item>) {
    const row = { ...items[i], ...values }
    const p = s.products.find((x) => x.id === row.productId)!
    if (values.qty !== undefined) {
      row.standard = priceFor(p, row.qty)
      row.price = row.standard
    }
    row.evidence = '手动调整'
    patch({ items: items.map((it, j) => (j === i ? row : it)) })
  }
  async function upload(f?: File) {
    if (!f || locked) return
    clearPause()
    working(true)
    fail('')
    try {
      const resp = await api<{ message: string }>('inquiry.xlsx', f)
      set(resp.message)
      notify('已读取清单，请核对后解析')
    } catch (e) {
      fail((e as Error).message)
    } finally {
      working(false)
      if (file.current) file.current.value = ''
    }
  }
  if (!s.customers.length)
    return (
      <Nothing>
        请先在
        <a className="link" href="#customers">
          客户管理
        </a>
        添加客户。
      </Nothing>
    )
  const custom = customer(s, q.customerId)
  return (
    <>
      <div className="heading">
        <div className="titleline">
          <button
            className="icon"
            aria-label="返回"
            onClick={() => nav(returnTo || (base ? 'quote/' + base.id : 'home'))}
          >
            <ArrowLeft />
          </button>
          {originMessage && (
            <a className="link" href={'#inbox/' + originMessage.id}>
              来源消息
            </a>
          )}
          {fromDesk && (
            <a className="link" href={'#chats/' + fromDesk}>
              返回会话
            </a>
          )}
          <h1>{manual ? (base ? '编辑报价' : '手动报价') : base ? '智能改单' : '智能询价'}</h1>
        </div>
        {!manual && (
          <span className="mode">
            <i />
            {originMessage?.channel === 'wechat_lab'
              ? '微信模拟 · 本地规则'
              : route?.mode === 'local'
                ? '本地规则模式'
                : route?.target
                  ? (route.mode === 'auto' ? '自动 · ' : '本次对话 · ') + route.target.model
                  : s.model
                    ? '服务默认 · ' + s.model
                    : '本地规则模式'}
          </span>
        )}
      </div>
      <div className={'editor ' + (manual ? 'manual' : '')}>
        <div className="editor-side">
          <section className="panel pad">
            <div className="stack">
              <label>
                客户
                <select
                  className="field"
                  value={q.customerId}
                  disabled={locked || !!original || !!fromDesk}
                  onChange={(e) => changeContext(e.target.value)}
                >
                  {s.customers.map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.name}　{c.contact}
                    </option>
                  ))}
                </select>
              </label>
              {!manual && (
                <label>
                  关联报价
                  <select
                    className="field"
                    value={base?.id || ''}
                    disabled={locked || !!original || !!fromDesk}
                    onChange={(e) =>
                      changeContext(
                        q.customerId,
                        s.quotes.find((v) => v.id === e.target.value)
                      )
                    }
                  >
                    <option value="">新建报价</option>
                    {s.quotes
                      .filter((v) => v.customerId === q.customerId && isOpen(v))
                      .map((v) => (
                        <option key={v.id} value={v.id}>
                          {v.id} · {v.title}
                        </option>
                      ))}
                  </select>
                </label>
              )}
            </div>
            {s.customers.find((c) => c.id === q.customerId)?.note && (
              <p className="sub">客户备注 · {s.customers.find((c) => c.id === q.customerId)?.note}</p>
            )}
            {!manual && (
              <>
                <div className="mini-heading">
                  <h2>
                    <MessageSquareText />
                    客户消息
                  </h2>
                  <a onClick={downloadSheet} href="/api/inquiry.xlsx" className="link">
                    <Download />
                    询价模板
                  </a>
                </div>
                <RecentInquiries
                  s={s}
                  open={openInquiry}
                  activeId={activeId}
                  onExpired={invalidate}
                  dirty={dirty}
                  paused={paused}
                  disabled={busy}
                />
                {restored && !expired && (
                  <p className="inquiry-hint" role="status">
                    已恢复解析成功时的内容，不含之后的手动修改。
                  </p>
                )}
                {reprice && (
                  <p className="inquiry-hint" role="status">
                    {repriceInput?.message ? '已带入待核对的消息。' : '请重新填写客户需求。'}
                    {repriceInput?.previousId &&
                      !source &&
                      '原报价 ' + repriceInput.previousId + ' 已结单或商品资料已变更，已切换为新建报价。'}
                    请核对日期、商品和关联报价，补全上下文后点击「解析询价」重新核价。
                  </p>
                )}
                {expired && (
                  <div className="warning inquiry-conflict" role="alert">
                    本次询价已失效。{expired}
                    <p>重新核价会读取最新资料，保留输入或最近一条消息。新建询价只保留未解析的输入。</p>
                    <div className="actions">
                      <button className="btn" onClick={() => restartPricing(false)} disabled={busy}>
                        重新核价
                      </button>
                      <button className="link" onClick={() => restartPricing(true)} disabled={busy}>
                        新建询价
                      </button>
                    </div>
                  </div>
                )}
                {thread.map((m, i) => (
                  <div className="bubble" key={i}>
                    {m}
                  </div>
                ))}
                <div className="composer">
                  <textarea
                    value={text}
                    disabled={locked}
                    placeholder={
                      comparison
                        ? '如需调整，请写明完整商品和两档数量…'
                        : res
                          ? '补充规格、数量或新的要求…'
                          : '粘贴客户的聊天记录，或上传 Excel 询价单…'
                    }
                    onKeyDown={(e) => {
                      if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') analyze()
                    }}
                    onChange={(e) => {
                      set(e.target.value)
                      clearPause()
                    }}
                  />
                  {originMessage?.channel !== 'wechat_lab' && (
                    <section className="model-strip">{selector}</section>
                  )}
                  <div>
                    <input
                      type="file"
                      ref={file}
                      accept=".xlsx"
                      hidden
                      onChange={(e) => upload(e.target.files?.[0])}
                    />
                    <button className="link" disabled={locked} onClick={() => file.current?.click()}>
                      <Paperclip />
                      上传 Excel
                    </button>
                    {analyzing ? (
                      <button className="btn primary stop-analysis" onClick={stop}>
                        <Square fill="currentColor" />
                        停止解析
                      </button>
                    ) : (
                      <button
                        className="btn primary"
                        disabled={locked || !!expired || !text.trim()}
                        onClick={analyze}
                      >
                        {busy ? '处理中…' : '解析询价'}
                        <ArrowUp />
                      </button>
                    )}
                  </div>
                </div>
                {s.demo && !locked && !thread.length && (
                  <div className="examples">
                    <small>试试这些消息</small>
                    {(base
                      ? [
                          base.items[0]
                            ? '如果' + base.items[0].name + '改成300个多少钱？'
                            : '如果纸袋改成300个多少钱？',
                          ...(base.id === 'QT-1026'
                            ? [
                                '纸袋改成300个吧，盒子先不要了，价格还是按原单价算吧。另外这周不用催我，下周三我联系你。',
                              ]
                            : []),
                          '这周不用催我，下周三联系。',
                        ]
                      : [
                          '牛皮纸袋500个，白色礼品盒200个，下周五交货。',
                          '帆布袋600个，感谢卡600张，三天后交货。',
                          '牛皮纸袋500个，小号白礼盒100个和200个分别多少钱？',
                        ]
                    ).map((t) => (
                      <button
                        key={t}
                        onClick={() => {
                          clearPause()
                          set(t)
                        }}
                      >
                        {t}
                        <ArrowRight size={14} />
                      </button>
                    ))}
                  </div>
                )}
                {res && (
                  <>
                    <div className="mini-heading">
                      <h2>回复建议</h2>
                      {freshReply && (
                        <button
                          className="link"
                          onClick={async () => {
                            try {
                              await navigator.clipboard.writeText(res.reply)
                              notify('已复制回复')
                            } catch {
                              notify('请选中文字复制')
                            }
                          }}
                        >
                          <Copy />
                          复制
                        </button>
                      )}
                    </div>
                    {freshReply ? (
                      <p className="reply">{res.reply}</p>
                    ) : (
                      <p className="sub" role="status">
                        {expired
                          ? '请重新核价后生成回复。'
                          : text.trim()
                            ? '有尚未解析的输入，请核对后重新解析。'
                            : comparisonClosed
                              ? '已返回草稿编辑，比较时的回复不再适用。'
                              : '报价已调整，请重新解析询价以更新回复建议。'}
                      </p>
                    )}
                    {freshReply &&
                      originMessage?.status === 'open' &&
                      originMessage.analysisId === res.traceId && (
                        <button
                          className="link"
                          disabled={busy}
                          onClick={async () => {
                            if (
                              originMessage.reply &&
                              originMessage.reply !== res.reply &&
                              !confirm('将替换消息中心已保存的回复草稿，是否继续？')
                            )
                              return
                            working(true)
                            try {
                              await api('messages', {
                                action: 'draft_reply',
                                id: originMessage.id,
                                revision: originMessage.revision,
                                reply: res.reply,
                              })
                              await reload()
                              notify('已保存到消息中心，尚未发送')
                            } catch (e) {
                              fail((e as Error).message)
                              void reload()
                            } finally {
                              working(false)
                            }
                          }}
                        >
                          存为回复草稿
                        </button>
                      )}
                    {!expired && !!res.priceLookups?.length && <PriceReview lookups={res.priceLookups} />}
                    <details className="steps">
                      <summary>
                        {res.engine === 'model' ? '模型解析' : '本地规则'} · {res.trace.length} 个处理步骤
                        <ChevronDown size={15} />
                      </summary>
                      <Trace steps={res.trace} />
                    </details>
                    <RunLink id={res.traceId} newTab />
                  </>
                )}
              </>
            )}
          </section>
        </div>
        {comparison ? (
          <section className="panel pad sheet">
            <div className="mini-heading first">
              <h2>方案对比</h2>
              <small>{custom}</small>
            </div>
            {expired || text.trim() ? (
              <p className="sub" role="status">
                请重新解析后再选择方案。
              </p>
            ) : (
              <QuoteOptions
                comparison={comparison}
                disabled={busy}
                onChoose={(option) => {
                  if (base || option.id || option.customerId !== q.customerId || option.status !== 'draft')
                    return
                  closeComparison(true)
                  update({ ...option, issuer: q.issuer, terms: q.terms })
                  markEdited(true)
                  notify('已带入所选商品，核对后可保存为草稿')
                }}
              />
            )}
            <div className="actions">
              <button
                className="link"
                disabled={busy || !!text.trim() || !!expired}
                onClick={() => set(thread.at(-1) || '')}
              >
                调整原询价
              </button>
              <button className="link" disabled={busy} onClick={() => closeComparison(true)}>
                返回编辑
              </button>
            </div>
            {error && (
              <div className="warning" role="alert">
                {error}
              </div>
            )}
          </section>
        ) : (
          <section className="panel pad sheet">
            <div className="mini-heading first">
              <h2>{preview ? (res?.mode === 'simulate' ? '价格试算' : '跟进建议') : '报价草稿'}</h2>
              <small>{base ? base.id + ' · V' + base.version : custom}</small>
            </div>
            {preview && (
              <div className="diff">
                {res?.mode === 'simulate'
                  ? '试算结果不会修改原报价。'
                  : '只更新跟进日期，不修改报价金额或状态。'}{' '}
                <button
                  className="link"
                  onClick={() => {
                    show(undefined)
                    result(undefined)
                  }}
                >
                  返回编辑
                </button>
              </div>
            )}
            <fieldset disabled={locked || !!expired}>
              <label>
                报价名称
                <input
                  maxLength={90}
                  className="field"
                  value={display.title}
                  placeholder="例如　门店春季包装"
                  onChange={(e) => patch({ title: e.target.value })}
                />
              </label>
              <div className="lines">
                <div className="line head">
                  <span>商品 / 阶梯单价</span>
                  <span>数量</span>
                  <span>单价（元）</span>
                  <span>小计</span>
                  <span />
                </div>
                {items.map((it, i) => (
                  <div className="line" key={it.productId}>
                    <div>
                      <b>{it.name}</b>
                      <small>
                        {money(it.standard, true)} / {it.unit}
                      </small>
                    </div>
                    <input
                      aria-label={it.name + '数量'}
                      className="field"
                      type="number"
                      min={1}
                      max={1000000}
                      value={it.qty || ''}
                      onChange={(e) => edit(i, { qty: Number(e.target.value) })}
                    />
                    <input
                      aria-label={it.name + '单价'}
                      className="field"
                      type="number"
                      min={0.01}
                      step={0.01}
                      value={it.price ? it.price / 100 : ''}
                      onChange={(e) => edit(i, { price: Math.round(Number(e.target.value) * 100) })}
                    />
                    <b>{money(it.price * it.qty)}</b>
                    <button
                      className="icon"
                      aria-label={'移除' + it.name}
                      onClick={() => patch({ items: items.filter((_, j) => i !== j) })}
                    >
                      <Trash2 />
                    </button>
                  </div>
                ))}
                {!items.length && (
                  <div className="empty">
                    <FileSpreadsheet size={28} />
                    {manual ? '从商品库添加报价商品' : '解析消息后，商品和报价会显示在这里'}
                  </div>
                )}
              </div>
              <div className="addline">
                <select
                  className="field compact"
                  value=""
                  onChange={(e) => add(e.target.value)}
                  aria-label="添加商品"
                >
                  <option value="">＋ 添加商品</option>
                  {s.products
                    .filter((p) => !items.some((x) => x.productId === p.id))
                    .map((p) => (
                      <option value={p.id} key={p.id}>
                        {p.name} · {p.sku}
                      </option>
                    ))}
                </select>
                <div>
                  {display.questions?.some((q) => q.startsWith('待核价「'))
                    ? '暂估合计'
                    : display.questions?.length
                      ? '已识别商品小计'
                      : '合计'}
                  　<strong>{money(total, true)}</strong>
                </div>
              </div>
            </fieldset>
            <div className="twocol inquiry-dates">
              <label>
                预计交货日
                <input
                  type="date"
                  className="field"
                  disabled={locked || !!expired}
                  value={display.delivery}
                  onChange={(e) => patch({ delivery: e.target.value })}
                />
              </label>
              <div>
                <label>
                  下次跟进
                  <input
                    type="date"
                    className="field"
                    disabled={locked || !!expired}
                    value={display.followUp || ''}
                    onChange={(e) => patch({ followUp: e.target.value })}
                  />
                </label>
                <label className="await-option">
                  <input
                    type="checkbox"
                    disabled={busy || !!expired || (!!preview && res?.mode !== 'followup')}
                    checked={!!display.awaitCustomer}
                    onChange={(e) => {
                      const awaitCustomer = e.target.checked
                      if (preview) {
                        markEdited(true)
                        show({ ...preview, awaitCustomer })
                      } else patch({ awaitCustomer })
                    }}
                  />
                  等待客户主动联系，仅作内部提醒
                </label>
              </div>
            </div>
            <fieldset disabled={locked || !!expired}>
              <details className="publicFields">
                <summary>报价方与对客说明</summary>
                <label>
                  报价方
                  <input
                    className="field"
                    maxLength={32}
                    value={display.issuer ?? (s.demo ? '青禾包装' : '')}
                    onChange={(e) => patch({ issuer: e.target.value })}
                    placeholder="填写公司名称"
                  />
                </label>
                <label>
                  报价说明（将出现在导出的报价单上）
                  <input
                    className="field"
                    maxLength={100}
                    value={display.terms || ''}
                    onChange={(e) => patch({ terms: e.target.value })}
                    placeholder="如报价有效期、运费或税费说明"
                  />
                </label>
              </details>
              <label>
                内部备注
                <textarea
                  className="field"
                  rows={2}
                  placeholder="补充定制要求或销售备注"
                  value={display.note}
                  onChange={(e) => patch({ note: e.target.value })}
                />
              </label>
              {display.questions?.map((v, i) => (
                <div className="warning" key={i}>
                  {v}{' '}
                  <button
                    className="link"
                    onClick={() => patch({ questions: q.questions.filter((_, j) => j !== i) })}
                  >
                    已手动处理
                  </button>
                </div>
              ))}
            </fieldset>
            {/logo|印字|烫金|覆膜|加印|印刷|定制/i.test(display.note) && (
              <div className="warning">有定制要求，请核实加工费是否已经计入单价。</div>
            )}
            {risks.map((r, i) => (
              <div key={i} className="warning">
                <TriangleAlert size={16} />
                {r}
              </div>
            ))}
            {base && <Diff before={base} after={{ ...display, total }} />}
            {error && (
              <div className="warning" role="alert">
                {error}
              </div>
            )}
            <div className="end">
              {base && !preview && <small>保存后生成新版本，需重新{s.user.personal ? '确认' : '审核'}</small>}
              {(!preview || res?.mode === 'followup') && (
                <button
                  className="btn primary"
                  disabled={
                    busy ||
                    !!expired ||
                    reprice ||
                    !display.title.trim() ||
                    (!items.length && !display.questions?.length)
                  }
                  onClick={save}
                >
                  <Save />
                  {preview ? '更新跟进日期' : '保存草稿'}
                </button>
              )}
            </div>
          </section>
        )}
      </div>
    </>
  )
}
