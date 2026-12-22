import { useState } from 'react'
import {
  ArrowLeft,
  CalendarClock,
  Check,
  ChevronRight,
  Download,
  Pencil,
  Printer,
  Sparkles,
  TriangleAlert,
} from 'lucide-react'
import type { Quote } from './types'
import type { Handoff } from './Inquiries'
import {
  api,
  canApprove,
  customer,
  money,
  nav,
  StatusTag,
  isOpen,
  Modal,
  roleLabels,
  RunLink,
  downloadSheet,
} from './shared'
import type { Props } from './shared'
import { Diff } from './Editor'
import { ConvertOrder } from './OrderActions'

const legacyPersonalActions: Record<string, string> = {
  提交本人复核: '转为待确认',
  本人复核通过: '本人确认报价',
}

export default function Detail({
  q,
  s,
  notify,
  reload,
  openInquiry,
  fromBoard,
  fromCustomer,
}: Props & { q: Quote; fromBoard?: boolean; fromCustomer?: string; openInquiry: (value: Handoff) => void }) {
  const [version, select] = useState(q)
  const [action, set] = useState(''),
    [busy, work] = useState(false),
    [error, fail] = useState('')
  const [date, follow] = useState(q.followUp),
    [waiting, waitForCustomer] = useState(!!q.awaitCustomer),
    [msg, note] = useState(''),
    [ack, confirm] = useState(false)
  const versions = [q, ...s.history.filter((v) => v.id === q.id)]
  const logs = s.logs.filter((e) => e.quoteId === q.id)
  const current = version.version === q.version
  const [reviewing, setReviewing] = useState(false)
  const [reviewError, setReviewError] = useState('')
  const original = logs.find((e) => e.action === '修订报价' && e.customerId === q.customerId)?.message.trim()
  const canReview =
    current &&
    q.status === 'draft' &&
    q.questions?.length > 0 &&
    versions.some((v) => v.version === q.version - 1 && v.customerId === q.customerId) &&
    original &&
    !/[\r\n]/.test(original)
  async function reviewMessage() {
    setReviewError('')
    setReviewing(true)
    try {
      const result = await api<Handoff>(`quotes/${q.id}/review?revision=${q.revision}`)
      if (location.hash !== '#quote/' + q.id) return
      const changed = result.res.draft.items.some(
        (item) => q.items.find((v) => v.productId === item.productId)?.price !== item.price
      )
      openInquiry({ ...result, reviewed: true })
      notify(
        changed
          ? '核对后单价有变化，请先比较新旧价格。草稿尚未保存。'
          : '已在本地核对原消息。保存前原草稿保持不变。'
      )
    } catch (e) {
      setReviewError((e as Error).message)
    } finally {
      setReviewing(false)
    }
  }
  const approved = current && ['approved', 'won', 'sent'].includes(q.status)
  const personal = s.user.personal
  const actions: Record<string, string> = {
    confirm: '确认报价',
    approve: '审核通过',
    reject: '退回草稿',
    submit: '提交审核',
    sent: '标记已发送',
    won: '标记已成交',
    lost: '标记未成交',
    followup: '调整跟进',
  }
  const details: Record<string, string> = {
    confirm: '请核对商品、金额和下方风险，确认后可导出正式报价。',
    approve: '核对商品、金额和交期后确认审核。',
    reject: personal ? '退回草稿后可修改报价，修改完成后再确认。' : '退回后可以继续修改，再次提交审核。',
    submit: '确认将此版本提交审核？审核通过后可以导出正式报价。',
    sent: '请在线下完成发送后再确认。系统仅记录状态，不会替你发送消息。',
    won: '成交后将结束本单的跟进提醒，报价将锁定。',
    lost: '本单将停止跟进并锁定，无法继续编辑。',
  }
  const next: Partial<Record<string, string>> = {
    draft: 'submit',
    pending: 'approve',
    approved: 'sent',
    sent: 'won',
  }
  const allowed = canApprove(s.user, q)
  const own = q.authorId === s.user.id || q.submittedBy === s.user.id
  const legacyPending = q.status === 'pending' && !s.demo && (!q.submittedBy || !q.authorId)
  const personalConfirmation = personal && (q.status === 'draft' || q.status === 'pending')
  const primary = personalConfirmation
    ? allowed
      ? 'confirm'
      : undefined
    : q.status === 'pending' && (!allowed || legacyPending)
      ? undefined
      : next[q.status]
  const checkRisk = (action === 'approve' || action === 'confirm') && !!q.warnings?.length
  function ask(name: string) {
    if (busy) return
    fail('')
    confirm(false)
    note('')
    follow(q.followUp)
    waitForCustomer(!!q.awaitCustomer)
    if (name === 'confirm' && !q.warnings?.length) {
      void commit(name)
      return
    }
    set(name)
  }
  async function commit(command = action) {
    if (busy) return
    work(true)
    try {
      await api('quotes', {
        action: command,
        quote: command === 'followup' ? { ...q, followUp: date, awaitCustomer: waiting } : q,
        message: action ? msg : '',
        acknowledge: checkRisk && ack,
      })
      set('')
      await reload()
      notify(command === 'confirm' ? '报价已确认，可导出正式报价。' : '已更新 · ' + actions[command])
    } catch (e) {
      fail((e as Error).message)
    } finally {
      work(false)
    }
  }
  const client = s.customers.find((c) => c.id === q.customerId)!
  return (
    <>
      <div className="heading noprint">
        <div className="titleline">
          <button
            className="icon"
            aria-label={fromCustomer ? '返回客户详情' : fromBoard ? '返回商机看板' : '返回报价中心'}
            onClick={() => nav(fromCustomer ? 'customers/' + fromCustomer : fromBoard ? 'board' : 'quotes')}
          >
            <ArrowLeft />
          </button>
          <h1>报价详情</h1>
          <StatusTag q={version} />
        </div>
        <div className="actions">
          {s.messages
            ?.filter(
              (m) =>
                m.quoteId === q.id &&
                m.version === version.version &&
                (m.roomId || m.channel === 'wechat_lab')
            )
            .slice(0, 1)
            .map((m) => (
              <a
                key={'desk-' + m.id}
                className="link"
                href={'#chats/' + (m.roomId || m.threadId || 'lab-' + m.customerId)}
              >
                返回会话
              </a>
            ))}
          {s.messages
            ?.filter((m) => m.quoteId === q.id && m.version === version.version)
            .map((m) => (
              <a key={m.id} className="btn" href={'#inbox/' + m.id}>
                来源消息
              </a>
            ))}
          {current && isOpen(q) && (
            <>
              <a className="btn" href={'#manual/' + q.id}>
                <Pencil />
                编辑
              </a>
              <a className="btn" href={'#new/' + q.id}>
                <Sparkles />
                智能改单
              </a>
              {q.status === 'pending' && allowed && (
                <button className="btn" onClick={() => ask('reject')}>
                  退回
                </button>
              )}
              {primary && (
                <button
                  className={primary === 'won' ? 'btn' : 'btn primary'}
                  disabled={busy}
                  onClick={() => ask(primary)}
                >
                  {actions[primary]}
                  <ChevronRight />
                </button>
              )}
            </>
          )}
          {current && (q.status === 'sent' || q.status === 'won') && (
            <ConvertOrder q={q} s={s} notify={notify} reload={reload} />
          )}
          {!current && (
            <button className="btn" onClick={() => select(q)}>
              返回当前版本
            </button>
          )}
        </div>
      </div>
      {!action && error && (
        <div role="alert" className="warning noprint">
          {error}
        </div>
      )}
      {current && personalConfirmation && !allowed && (
        <div className="warning noprint">无法确认此版本的归属，请核对报价内容后重新保存。</div>
      )}
      <div className="detail">
        <div className="mincol">
          <section className="panel paper">
            <div className="paper-title">
              <div>
                <small>
                  {version.id}　/　V{version.version}　{!current && '历史版本'}
                </small>
                <h2>{version.title}</h2>
              </div>
              <b>{version.issuer && version.issuer + '　'}报价单</b>
            </div>
            <div className="facts">
              <div>
                <small>客户</small>
                <b>{version.clientName || client.name}</b>
              </div>
              <div>
                <small>联系人</small>
                {version.clientName ? version.clientContact || '—' : client.contact || '—'}
              </div>
              <div>
                <small>报价日期</small>
                {version.date}
              </div>
              <div>
                <small>预计交货日</small>
                {version.delivery || '待确认'}
              </div>
            </div>
            <div className="scroll">
              <table className="lines-table">
                <thead>
                  <tr>
                    <th>商品名称</th>
                    <th>数量</th>
                    <th>单价</th>
                    <th>小计</th>
                  </tr>
                </thead>
                <tbody>
                  {version.items.map((it) => (
                    <tr key={it.productId}>
                      <td>
                        <b>{it.name}</b>
                        <small>{it.sku}</small>
                      </td>
                      <td>
                        {it.qty} {it.unit}
                      </td>
                      <td>
                        {money(it.price, true)}
                        {it.price !== it.standard && (
                          <small className="noprint">阶梯价 {money(it.standard, true)}</small>
                        )}
                      </td>
                      <td>{money(it.price * it.qty, true)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <div className="total">
              合计人民币　<strong>{money(version.total, true)}</strong>
            </div>
            <p className="terms">{version.terms || '请核对商品、数量与交期，确认时请注明报价单号及版本。'}</p>
            {approved ? (
              <div className="end noprint">
                <button className="btn" onClick={() => window.print()}>
                  <Printer />
                  打印 / PDF
                </button>
                <a
                  className="btn primary"
                  onClick={downloadSheet}
                  href={'/api/quotes/' + q.id + '/export?revision=' + q.revision}
                >
                  <Download />
                  导出 Excel
                </a>
              </div>
            ) : (
              <p className="noprint sub">
                {current
                  ? personal
                    ? '确认后可导出正式报价，系统不会自动发送给客户。'
                    : '审核通过后可导出正式报价。'
                  : '历史版本仅供核对。'}
              </p>
            )}
            {!approved && <div className="printonly">非正式报价 · 仅供内部核对</div>}
          </section>
          <section className="panel pad noprint notes">
            <h2>核价依据</h2>
            {canReview && (
              <>
                <button className="btn" disabled={reviewing || busy} onClick={reviewMessage}>
                  <Sparkles />
                  {reviewing ? '核对中…' : '重新核对原消息'}
                </button>
                <p className="sub">本地预览核价结果和回复建议，手动保存后才会生成新版本。</p>
                {reviewError && (
                  <div role="alert" className="warning">
                    {reviewError}
                  </div>
                )}
              </>
            )}
            {version.questions?.map((v, i) => (
              <div key={i} className="warning">
                {v}
              </div>
            ))}
            {version.warnings?.map((v, i) => (
              <div key={i} className="warning">
                <TriangleAlert size={16} />
                {v}
              </div>
            ))}
            {version.note && <p>备注　{version.note}</p>}
            {version.items.map((i) => (
              <div className="evidence" key={i.productId}>
                <b>{i.name}</b>
                <span>
                  阶梯价 {money(i.standard, true)} / {i.unit}
                </span>
                <small>{i.evidence || '手动添加'}</small>
              </div>
            ))}
            {versions.find((v) => v.version === version.version - 1) && (
              <Diff before={versions.find((v) => v.version === version.version - 1)!} after={version} />
            )}
          </section>
        </div>
        <div className="noprint mincol stack">
          {!personal && (
            <section className="panel pad qf-approval">
              <h2>报价审核</h2>
              {s.demo && <p>演示工作区允许同一人提交和确认，仅供体验流程。</p>}
              {(version.authorName || version.submitterName || version.reviewerName) && (
                <dl>
                  {version.authorName && (
                    <>
                      <dt>制单人</dt>
                      <dd>{version.authorName}</dd>
                    </>
                  )}
                  {version.submitterName && (
                    <>
                      <dt>提交人</dt>
                      <dd>{version.submitterName}</dd>
                    </>
                  )}
                  {version.reviewerName && (
                    <>
                      <dt>审核人</dt>
                      <dd>{version.reviewerName}</dd>
                    </>
                  )}
                </dl>
              )}
              {!s.demo && current && q.status === 'draft' && <p>提交后，需由其他管理员或审核员审核。</p>}
              {!s.demo && current && q.status === 'pending' && (
                <p>
                  {legacyPending
                    ? '本版制单人或提交人记录不全，请退回草稿，重新保存并提交。'
                    : allowed
                      ? '请核对价格、库存和交期后审核。'
                      : own
                        ? '你是本版的制单人或提交人，不能自行审核。请由另一位管理员或审核员处理。'
                        : '销售账号不能审核，请由管理员或审核员处理。'}
                  {!allowed && (
                    <a href="#settings">{s.user.role === 'admin' ? '邀请审核员' : '查看团队成员'}</a>
                  )}
                </p>
              )}
            </section>
          )}
          <section className="panel pad">
            <h2>商机跟进</h2>
            <p className="sub">
              {customer(s, q.customerId)}　{client.phone || client.contact}
            </p>
            {q.sentAt && (
              <p className="sub">标记发送于 {q.sentAt.slice(0, 16).replace('T', ' ')}（北京时间）</p>
            )}
            {isOpen(q) ? (
              <>
                {q.awaitCustomer && <p>等待客户主动联系，仅作内部提醒</p>}
                <button className="followlink" onClick={() => ask('followup')}>
                  <CalendarClock size={17} />{' '}
                  {q.followUp || (q.awaitCustomer ? '设置内部提醒' : '安排下次跟进')}
                  <Pencil size={15} />
                </button>
                <button className="mutelink" onClick={() => ask('lost')}>
                  标记未成交
                </button>
              </>
            ) : (
              <p>已结束跟进</p>
            )}
          </section>
          <section className="panel pad">
            <h2>报价版本</h2>
            {versions.map((v) => (
              <button
                className={'version ' + (version.version === v.version ? 'selected' : '')}
                key={v.version}
                onClick={() => select(v)}
              >
                <b>
                  V{v.version} {v === q ? '当前' : ''}
                </b>
                <span>{money(v.total)}</span>
                {version.version === v.version ? <Check size={15} /> : <ChevronRight size={15} />}
              </button>
            ))}
          </section>
          <section className="panel pad">
            <h2>跟进记录</h2>
            {!logs.length && <p className="sub">暂无操作记录</p>}
            {logs.map((l) => (
              <div className="entry" key={l.id}>
                <b>{personal ? legacyPersonalActions[l.action] || l.action : l.action}</b>
                <small>{l.at.slice(5, 16).replace('T', ' ')}</small>
                {l.actorName && (
                  <p>
                    操作人　{l.actorName}
                    {!personal &&
                      l.actorRole &&
                      roleLabels[l.actorRole] !== l.actorName &&
                      ' · ' + roleLabels[l.actorRole]}
                  </p>
                )}
                {l.message && <p>{l.message}</p>}
                <RunLink id={l.traceId} />
              </div>
            ))}
          </section>
        </div>
      </div>
      {action && (
        <Modal
          title={actions[action]}
          close={() => {
            if (!busy) set('')
          }}
        >
          <h3>
            {q.title} · V{q.version}　{money(q.total, true)}
          </h3>
          {action === 'followup' ? (
            <div className="twocol align">
              <input
                aria-label="下次跟进"
                className="field"
                type="date"
                value={date}
                onChange={(e) => follow(e.target.value)}
              />
              <button className="link" onClick={() => follow('')}>
                清除提醒
              </button>
            </div>
          ) : (
            <>
              <p>{details[action]}</p>
              {action === 'confirm' && (
                <div className="qf-personal-summary">
                  <div>
                    <b>{q.clientName || client.name}</b>
                    <span>{q.delivery ? '预计交付 ' + q.delivery : '交期待确认'}</span>
                  </div>
                  {q.items.map((row) => (
                    <div key={row.productId}>
                      <span>{row.name}</span>
                      <span>
                        {row.qty} {row.unit} × {money(row.price, true)} ={' '}
                        <b>{money(row.qty * row.price, true)}</b>
                      </span>
                    </div>
                  ))}
                </div>
              )}
              {['approve', 'reject', 'submit', 'confirm'].includes(action) && (
                <p>
                  {personal
                    ? '本次操作会记录你的姓名和时间，不会自动发送给客户。'
                    : s.demo
                      ? '本次为演示操作，允许同一人提交和确认。'
                      : action === 'submit'
                        ? '提交后由其他管理员或审核员处理，制单人和提交人均不能审核。'
                        : '本次审核将记录你的姓名和角色。'}
                </p>
              )}
            </>
          )}
          {action === 'followup' && (
            <label className="inline">
              <input type="checkbox" checked={waiting} onChange={(e) => waitForCustomer(e.target.checked)} />
              等待客户主动联系，仅作内部提醒
            </label>
          )}
          {checkRisk && (
            <>
              {q.warnings.map((t) => (
                <div key={t} className="warning">
                  {t}
                </div>
              ))}
              <label className="inline">
                <input type="checkbox" checked={ack} onChange={(e) => confirm(e.target.checked)} />
                已核实以上风险，同意本次报价
              </label>
            </>
          )}
          <label>
            操作备注（可选）
            <textarea rows={2} className="field" value={msg} onChange={(e) => note(e.target.value)} />
          </label>
          {error && <div className="warning">{error}</div>}
          <div className="end">
            <button className="btn" disabled={busy} onClick={() => set('')}>
              取消
            </button>
            <button className="btn primary" onClick={() => commit()} disabled={busy || (checkRisk && !ack)}>
              {action === 'confirm' ? '确认正式报价' : '确认' + actions[action]}
            </button>
          </div>
        </Modal>
      )}
    </>
  )
}
