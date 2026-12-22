import { useEffect, useState } from 'react'
import { createPortal } from 'react-dom'
import {
  Inbox as Tray,
  Plus,
  Copy,
  Check,
  Search,
  ArrowUpRight,
  ArrowLeft,
  Sparkles,
  Archive,
} from 'lucide-react'
import { api, ApiError, customer, isOpen, Modal, nav, RunLink, type Props } from './shared'
import { useAnalysis, type Handoff, type InquiryLaunch } from './Inquiries'
import type { InboxMessage as Message } from './types'
import MailImport, { makeMailDraft, type MailPreview } from './MailImport'
import MailThread, { MailExcerpt, previewSource } from './MailThread'
import { useModelPicker } from './ModelPicker'
import { downloadBlob } from './shared'
import Delivery, { SimulatedReply } from './Delivery'
import { customerEmails } from './customerEmail'
import './inbox.css'

const manualChannels = { wechat: '微信', email: '邮件', phone: '电话', other: '其他' }
const channels = { ...manualChannels, web: '网页会话', wecom: '微信客服', wechat_lab: '微信客服模拟' }
function sourceLabel(m: Message) {
  if (m.channel === 'wechat_lab') return '微信客服模拟 · 仅本机'
  if (m.roomId) return '网页客户留言'
  if (m.connected) return channels[m.channel] + '同步'
  if (m.channel === 'email' && m.externalId?.startsWith('eml:')) return '邮件文件导入'
  return channels[m.channel] + ' · 手动录入'
}
const stages = { open: '待回复', replied: '已回复', archived: '已归档' }
const shortDate = (v: string) => v.slice(5, 16).replace('T', ' ').replace('-', '/')
type InboxProps = Props & { id?: string; open: (value: InquiryLaunch) => void }

// A toolbar entry is workspace-wide. Only an explicit customer profile can
// bind this form to a customer, never a room selected by a background refresh.
export function ManualEntry({
  s,
  reload,
  customerId,
}: Pick<Props, 's' | 'reload'> & { customerId?: string }) {
  const [origin, show] = useState('')
  if (!s.customers.length) return null
  return (
    <>
      <button className={customerId ? 'qfd-link' : 'btn'} onClick={() => show(location.hash)}>
        录入来信
      </button>
      {origin &&
        createPortal(
          <Capture
            s={s}
            fixedCustomer={customerId}
            close={() => show('')}
            done={(id) => {
              show('')
              void reload()
              if (location.hash === origin) nav('inbox/' + id)
            }}
          />,
          document.body
        )}
    </>
  )
}

function Capture({
  s,
  close,
  done,
  mail,
  fixedCustomer,
}: Pick<Props, 's'> & {
  mail?: MailPreview
  fixedCustomer?: string
  close: () => void
  done: (id: string) => void
}) {
  const [channel, setChannel] = useState(mail ? 'email' : 'wechat')
  const [sender, setSender] = useState(mail?.sender || '')
  const [selected, choose] = useState('')
  const customerId = fixedCustomer ?? selected
  const [text, setText] = useState(mail?.text || '')
  const [keepOriginal, keep] = useState(false)
  const [externalId, reference] = useState(mail?.externalId || '')
  const [error, fail] = useState('')
  const [busy, work] = useState(false)
  const from = sender.trim().toLowerCase()
  const previous = new Set(
    (s.messages || [])
      .filter((m) => m.channel === channel && m.sender?.toLowerCase() === from)
      .map((m) => m.customerId)
  )
  const matches =
    from && !fixedCustomer
      ? s.customers.filter(
          (c) =>
            previous.has(c.id) ||
            (channel === 'email' && customerEmails(c).includes(from)) ||
            (!!mail?.name && c.contact === mail.name) ||
            [c.name, c.contact, c.phone].some((v) => v?.toLowerCase() === from)
        )
      : []
  async function create() {
    work(true)
    fail('')
    try {
      const created = await api<Message>('messages', {
        action: 'capture',
        channel,
        customerId,
        text,
        sender,
        externalId,
        sentAt: mail?.sentAt,
        subject: mail?.subject,
        previewId: mail?.previewId,
        mailSource: previewSource(mail),
        keepOriginal: (!!mail && keepOriginal && text.trim() !== mail.text) || undefined,
      })
      done(created.id)
    } catch (e) {
      fail((e as Error).message)
    } finally {
      work(false)
    }
  }
  const duplicate = error.match(/MSG-[a-f0-9]{16}/)?.[0]
  return (
    <Modal
      title="录入客户消息"
      close={() => {
        if (!busy) close()
      }}
    >
      <form
        className="stack inbox-form"
        onSubmit={(e) => {
          e.preventDefault()
          if (!busy) void create()
        }}
      >
        <label>
          消息来源
          <select
            disabled={!!mail}
            className="field"
            value={channel}
            onChange={(e) => setChannel(e.target.value)}
          >
            {Object.entries(manualChannels).map(([v, t]) => (
              <option value={v} key={v}>
                {t}
              </option>
            ))}
          </select>
        </label>
        <label>
          发件人或联系人
          <input
            className="field"
            placeholder="姓名、手机号或邮箱（可选）"
            readOnly={!!mail}
            value={sender}
            maxLength={254}
            onChange={(e) => setSender(e.target.value)}
          />
        </label>
        {matches.length > 0 && (
          <div className="actions">
            <small>{matches.length === 1 ? '可能是' : '有多位符合，核对后选择'}</small>
            {matches.map((c) => (
              <button className="link" key={c.id} type="button" onClick={() => choose(c.id)}>
                {c.name}
              </button>
            ))}
          </div>
        )}
        <label>
          归属客户
          <select
            className="field"
            disabled={!!fixedCustomer}
            required
            value={customerId}
            onChange={(e) => choose(e.target.value)}
          >
            <option value="">请选择客户</option>
            {s.customers.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}　{c.contact}
              </option>
            ))}
          </select>
        </label>
        {mail && (
          <small>
            请删去签名、转发和历史引用，只保留本次询价。
            {mail.sentAt.slice(0, 10) !== s.today
              ? '原邮件日期与今天不同或未知，请把“昨天”等相对时间改为明确日期后再录入。'
              : ''}
          </small>
        )}
        <label>
          消息正文
          <textarea
            className="field"
            rows={5}
            required
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder="粘贴客户的原话"
          />
        </label>
        {mail && previewSource(mail) && (
          <MailExcerpt
            original={mail.text}
            text={text}
            busy={busy}
            keep={keepOriginal}
            change={(next) => {
              setText(next)
              keep(false)
            }}
            preserve={keep}
          />
        )}
        <details hidden={!!mail}>
          <summary>来源编号（可选）</summary>
          <input
            className="field"
            aria-label="来源编号"
            maxLength={128}
            value={externalId}
            onChange={(e) => reference(e.target.value)}
          />
          <small>相同来源编号只录入一次。无编号时按当天、渠道、客户和正文去重。</small>
        </details>
        {!mail && <small>仅保存到消息中心。请在那里核对原文并解析询价，录入不会发送消息。</small>}
        {error && (
          <div className="warning" role="alert">
            {error}{' '}
            {duplicate && (
              <button type="button" className="link" onClick={() => done(duplicate)}>
                查看已有消息
              </button>
            )}
          </div>
        )}
        <div className="end">
          <button className="btn primary" disabled={!text.trim() || !customerId || busy}>
            确认录入
          </button>
        </div>
      </form>
    </Modal>
  )
}

function MessageBody({
  s,
  notify,
  reload,
  open,
  m,
  jump,
}: InboxProps & { m: Message; jump: (id: string) => void }) {
  const [baseId, setBase] = useState(m.baseId || '')
  const [reply, edit] = useState(m.reply || '')
  const [original, remember] = useState(m)
  const [error, fail] = useState('')
  const [checked, check] = useState(false)
  const [busy, work] = useState(false)
  const { analyze, analyzing, stop, paused } = useAnalysis(fail, reload)
  const locked = busy || analyzing
  const changed = reply !== (original.reply || '')
  const conflict = m.revision !== original.revision && changed
  const lab = m.channel === 'wechat_lab'
  const email = m.channel === 'email'
  const picker = useModelPicker(s, reload, { mode: 'local' }, { busy: locked })
  const route = email ? picker.route : undefined
  const account = s.customers.find((c) => c.id === m.customerId)
  const emails = account ? customerEmails(account) : []
  const demo = s.demo && s.user.role === 'demo'
  const quotes = s.quotes.filter((q) => q.customerId === m.customerId && isOpen(q))
  const current = quotes.find((q) => q.id === baseId)
  const linked = s.quotes.find((q) => q.id === m.quoteId)
  const related = s.messages
    ?.filter((other) => other.customerId === m.customerId && other.id !== m.id)
    .slice(0, 4)
  useEffect(() => {
    if (!changed) {
      remember(m)
      edit(m.reply || '')
      check(false)
    }
  }, [m.revision])
  async function update(action: string) {
    work(true)
    fail('')
    try {
      const next = await api<Message>('messages', {
        action,
        id: m.id,
        revision: m.revision,
        reply,
        confirmed: checked,
      })
      remember(next)
      edit(next.reply || '')
      check(false)
      await reload()
      notify(
        action === 'draft_reply'
          ? '回复草稿已保存'
          : action === 'record_reply'
            ? '已登记外部回复'
            : '消息状态已更新'
      )
    } catch (e) {
      fail((e as Error).message)
      if (e instanceof ApiError && e.status === 409) void reload()
    } finally {
      work(false)
    }
  }
  async function resume() {
    work(true)
    fail('')
    const here = location.hash
    try {
      const value = await api<Handoff>('inquiries/' + m.analysisId)
      if (location.hash === here) open({ ...value, restored: true, route })
    } catch (e) {
      fail((e as Error).message + ' 可重新解析当前消息。')
    } finally {
      work(false)
    }
  }
  function parse() {
    if (m.analysisId && !confirm('重新解析将替换这条消息已有的询价结果。确认继续？')) return
    if (
      email &&
      route?.mode !== 'local' &&
      !window.confirm(
        '本次核价可能向 ' +
          (route?.target?.model || s.model) +
          ' 发送核对后的正文、相关目录、报价和该客户的部分历史，并产生费用。请确认可以分享。\n\n' +
          m.text
      )
    )
      return
    void analyze(
      {
        route,
        message: m.text,
        customerId: m.customerId,
        current: current || null,
        messageId: m.id,
        messageRevision: m.revision,
      },
      (res) => open({ message: m.text, res, source: current, route })
    )
  }
  return (
    <article className="inbox-body">
      <header>
        <div>
          <h2>{customer(s, m.customerId)}</h2>
          <small>
            {sourceLabel(m)} {m.sender && ' · ' + m.sender} · {shortDate(m.createdAt)} 录入
          </small>
        </div>
        {m.status === 'archived' ? (
          <button className="btn" disabled={locked} onClick={() => update('reopen_message')}>
            恢复消息
          </button>
        ) : m.status === 'open' ? (
          <button className="link" disabled={locked || changed} onClick={() => update('archive_message')}>
            <Archive />
            归档
          </button>
        ) : (
          <small>{lab ? '已模拟回复' : '已回复'}</small>
        )}
      </header>
      {m.channel === 'email' &&
        m.sender &&
        emails.length > 0 &&
        !emails.includes(m.sender.trim().toLowerCase()) && (
          <small className="warning">来信地址与客户档案中的邮箱不同。回复仍发往原地址，请核对收件人。</small>
        )}
      {m.subject && <h3>{m.subject}</h3>}
      {m.sentAt && !lab && (
        <small>
          {m.channel === 'email' ? '原邮件时间' : '来信时间'} {m.sentAt.slice(0, 16).replace('T', ' ')}
          （北京时间）
        </small>
      )}
      <div className="inbox-text">{m.text}</div>
      {email && (
        <MailThread
          m={m}
          s={s}
          disabled={locked || changed}
          jump={jump}
          choose={
            m.status === 'open' && !linked
              ? (id) => {
                  setBase(id)
                  notify('已选 ' + id + '，核对版本后再解析本次来信')
                }
              : undefined
          }
        />
      )}
      {lab && demo && (
        <div className="actions">
          <strong>本机模拟，不对外发送</strong>
          <button
            className="link"
            disabled={changed || locked}
            onClick={() => nav('channels/' + m.customerId)}
          >
            查看模拟会话 <ArrowUpRight />
          </button>
        </div>
      )}
      {linked ? (
        <div className="inbox-origin">
          <a className="link" href={'#quote/' + linked.id}>
            {linked.id} · V{m.version}　{linked.title}
            <ArrowUpRight />
          </a>
          {s.orders
            ?.filter((o) => o.quoteId === linked.id && o.quoteVersion === m.version)
            .map((o) => (
              <a key={o.id} className="link" href={'#orders/' + o.id}>
                关联订单 {o.id}
                <ArrowUpRight />
              </a>
            ))}
          {linked.version !== m.version && <small>已更新至 V{linked.version}，回复前请核对新版。</small>}
          {linked.awaitCustomer && (
            <p>等待客户主动联系{linked.followUp ? '，' + linked.followUp + ' 仅作内部提醒' : ''}。</p>
          )}
        </div>
      ) : (
        m.status !== 'archived' && (
          <div className="inbox-origin">
            <div className="actions">
              <select
                aria-label="询价关联报价"
                className="field"
                disabled={locked}
                value={baseId}
                onChange={(e) => setBase(e.target.value)}
              >
                <option value="">新建报价</option>
                {quotes.map((q) => (
                  <option key={q.id} value={q.id}>
                    {q.id} · {q.title}
                  </option>
                ))}
                {baseId && !current && <option value={baseId}>原报价已结单，请重新选择</option>}
              </select>
              {analyzing ? (
                <button className="btn" onClick={stop}>
                  停止解析
                </button>
              ) : (
                <>
                  {m.analysisId && (
                    <button className="btn primary" disabled={locked || changed} onClick={resume}>
                      继续询价
                    </button>
                  )}
                  <button
                    className={'btn' + (!m.analysisId ? ' primary' : '')}
                    disabled={locked || changed || (!!baseId && !current)}
                    onClick={parse}
                  >
                    <Sparkles />
                    {m.analysisId ? '重新解析' : '解析并核价'}
                  </button>
                </>
              )}
            </div>
            {changed && <small>请先保存回复草稿，再切换到询价。</small>}
            {(m.sentAt || m.createdAt).slice(0, 10) !== s.today && (
              <small>解析中的“昨天”等相对时间以今天为准，请核对原消息日期。</small>
            )}
            {email ? (
              <div className="mail-analyze">
                {picker.selector}
                <small>
                  {route?.mode === 'local'
                    ? '邮件默认在本机核价，不调用外部模型。'
                    : '核价前请核对正文与共享范围。'}
                </small>
              </div>
            ) : lab ? (
              <small>此消息仅用本机规则核价，不调用外部模型。</small>
            ) : (
              s.model && <small>解析会将询价内容发送至已启用的模型，请先核对可分享范围。</small>
            )}
            {paused && <small>解析已停止，请核对最新状态后再试。</small>}
          </div>
        )
      )}
      {error && (
        <div role="alert" className="warning">
          {error}
        </div>
      )}
      {m.connected && !lab && !s.demo && (
        <Delivery
          key={m.id + ':' + m.revision}
          m={m}
          admin={s.user.role === 'admin'}

          reload={reload}
          notify={notify}
          disabled={changed || locked || conflict}
        />
      )}
      {m.status === 'open' && m.delivery !== 'sending' && m.delivery !== 'unknown' && (
        <section className="inbox-compose">
          <div className="paneltitle">
            <h3>回复草稿</h3>
            <div className="actions">
              {m.channel === 'email' && m.sender?.includes('@') && (
                <button
                  className="link"
                  disabled={!reply.trim() || conflict}
                  onClick={() => {
                    try {
                      const subject = 'Re: ' + (m.subject || '询价回复')
                      downloadBlob(
                        makeMailDraft(m.sender!, Array.from(subject).slice(0, 200).join(''), reply),
                        m.id + '-reply.eml'
                      )
                      notify('已生成未发送的邮件草稿，请在邮件客户端核对收件人与正文')
                    } catch (e) {
                      fail((e as Error).message)
                    }
                  }}
                >
                  导出邮件草稿
                </button>
              )}
              <button
                className="link"
                disabled={!reply.trim() || conflict}
                onClick={async () => {
                  try {
                    await navigator.clipboard.writeText(reply)
                    notify(lab ? '已复制模拟回复' : '已复制，仍需在原渠道发送')
                  } catch {
                    fail('请选中文字复制')
                  }
                }}
              >
                <Copy />
                复制
              </button>
            </div>
          </div>
          <textarea
            className="field"
            aria-label="回复草稿"
            maxLength={lab ? 3000 : undefined}
            rows={4}
            placeholder="可直接填写，或解析询价后将回复建议存为草稿"
            value={reply}
            disabled={locked}
            onChange={(e) => {
              edit(e.target.value)
              check(false)
            }}
          />
          {conflict && (
            <p role="alert" className="warning">
              有更新的记录。请复制尚未保存的输入，再
              <button
                className="link"
                onClick={() => {
                  edit(m.reply || '')
                  remember(m)
                  check(false)
                }}
              >
                载入最新内容
              </button>
              。
            </p>
          )}
          {!m.roomId && !m.connected && !lab && (
            <label className="inline">
              <input
                type="checkbox"
                checked={checked}
                onChange={(e) => check(e.target.checked)}
                disabled={locked || conflict}
              />
              我已在原渠道发送以上内容
            </label>
          )}
          <div className="actions">
            {lab && (
              <a className="btn" href={'#chats/' + m.id}>
                在会话中查看建议
              </a>
            )}
            <button
              className="btn"
              disabled={locked || !reply.trim() || !changed || conflict}
              onClick={() => update('draft_reply')}
            >
              保存回复草稿
            </button>
            {lab ? (
              demo && (
                <SimulatedReply
                  key={m.id + ':' + m.revision}
                  m={m}
                  disabled={changed || locked || conflict}
                  reload={reload}
                  notify={notify}
                />
              )
            ) : m.roomId ? (
              <button
                className="btn primary"
                disabled={locked || changed || conflict}
                onClick={() => nav('chats/' + m.roomId + '/' + m.id + '/reply')}
              >
                前往会话回复
              </button>
            ) : m.connected ? null : (
              <button
                className="btn primary"
                disabled={locked || !checked || !reply.trim() || conflict}
                onClick={() => update('record_reply')}
              >
                <Check />
                登记已回复
              </button>
            )}
          </div>
          <small>
            {lab
              ? '保存草稿后可模拟回复，不会发送到微信。'
              : m.roomId
                ? '保存草稿后到会话中核对并发送。'
                : m.connected
                  ? '保存后在上方确认提交。'
                  : '这里只记录回复结果。'}
            报价{s.user.personal ? '确认' : '审核'}及发送状态需在报价详情中单独处理。
          </small>
        </section>
      )}
      {m.status === 'replied' && (
        <section>
          <h3>{lab ? '已模拟回复' : '已登记回复'}</h3>
          <p className="inbox-text">{m.reply}</p>
          <small>
            {m.repliedBy} · {m.repliedAt ? shortDate(m.repliedAt) : '时间未记录'}
          </small>
        </section>
      )}
      <footer>
        <small>
          {m.id} · {m.updatedBy} 更新于 {shortDate(m.updatedAt)}
        </small>
        <RunLink id={m.traceId} />
      </footer>
      {!!related?.length && (
        <details>
          <summary>该客户的其他消息</summary>
          {related.map((r) => (
            <a className="inbox-related" key={r.id} href={'#inbox/' + r.id}>
              {shortDate(r.createdAt)}　{r.text}
            </a>
          ))}
        </details>
      )}
    </article>
  )
}

export default function Inbox(props: InboxProps) {
  const { s, id: target, reload } = props
  const id = target === 'mail' ? undefined : target
  const [mailOnly, emailsOnly] = useState(target === 'mail')
  const [filter, select] = useState('all')
  const [query, search] = useState('')
  const [capture, show] = useState(false)
  const [preview, setPreview] = useState(false)
  const [mail, selectMail] = useState<MailPreview>()
  const all = s.messages || []
  useEffect(() => {
    if (target === 'mail') {
      emailsOnly(true)
      reset()
    } else if (target && all.find((m) => m.id === target)?.channel !== 'email') emailsOnly(false)
  }, [target])
  const visible = all.filter(
    (m) =>
      (!mailOnly || m.channel === 'email') &&
      (filter === 'all' || m.status === filter) &&
      [customer(s, m.customerId), m.text, m.sender, m.subject, m.quoteId, m.id, m.externalId]
        .join(' ')
        .toLowerCase()
        .includes(query.trim().toLowerCase())
  )
  const current = id ? visible.find((m) => m.id === id) : visible[0]
  function reset() {
    select('all')
    search('')
  }
  function done(key: string) {
    show(false)
    reset()
    if (!mail) emailsOnly(false)
    void reload()
    nav('inbox/' + key)
  }
  return (
    <>
      <div className="heading">
        <div>
          <h1>消息中心</h1>
          <p>
            {s.demo
              ? '演示工作区不读取微信和邮箱。可在本机模拟微信客服收发。'
              : '微信标签仅记录来源。授权渠道同步的来信，需先在「渠道接入」核对归属。'}
          </p>
        </div>
        <div className="actions">
          {s.demo && s.user.role === 'demo' && (
            <a className="btn" href="#channels/wechat-lab">
              微信模拟
            </a>
          )}
          <a className="btn" href="#channels">
            渠道接入
          </a>
          <a href="#chats" className="btn">
            网页会话
          </a>
          {!!s.customers.length && (
            <button className="btn" onClick={() => setPreview(true)}>
              导入邮件
            </button>
          )}
          {s.customers.length ? (
            <button
              className="btn primary"
              onClick={() => {
                selectMail(undefined)
                show(true)
              }}
            >
              <Plus />
              录入消息
            </button>
          ) : (
            <a className="btn primary" href="#customers">
              先添加客户
            </a>
          )}
        </div>
      </div>
      {preview && (
        <MailImport
          onClose={() => setPreview(false)}
          onImport={(v) => {
            setPreview(false)
            selectMail(v)
            show(true)
          }}
        />
      )}
      {capture && <Capture s={s} mail={mail} close={() => show(false)} done={done} />}
      <div className={'inbox-layout ' + (id ? 'inbox-picked' : '')}>
        <section className="inbox-list">
          <div className="inbox-filter">
            <label>
              <Search size={16} />
              <input
                type="search"
                placeholder="搜索客户、消息或编号"
                aria-label="搜索客户消息"
                value={query}
                onChange={(e) => {
                  search(e.target.value)
                  if (id) nav('inbox')
                }}
              />
            </label>
            <label className="mail-filter">
              <input
                type="checkbox"
                checked={mailOnly}
                onChange={(e) => {
                  emailsOnly(e.target.checked)
                  reset()
                  nav(e.target.checked ? 'inbox/mail' : 'inbox')
                }}
              />
              只看邮件
            </label>
            <div>
              {Object.entries({ all: '全部', ...stages }).map(([k, v]) => (
                <button
                  key={k}
                  aria-pressed={filter === k}
                  onClick={() => {
                    select(k)
                    nav('inbox')
                  }}
                >
                  {v}
                </button>
              ))}
            </div>
          </div>
          {visible.map((m) => (
            <a
              key={m.id}
              className="inbox-item"
              href={'#inbox/' + m.id}
              aria-current={m.id === current?.id ? 'page' : undefined}
            >
              <div>
                <strong>{customer(s, m.customerId)}</strong>
                <small>{shortDate(m.createdAt)}</small>
              </div>
              {m.channel === 'email' && m.subject && <strong className="mail-subject">{m.subject}</strong>}
              <p>{m.text}</p>
              <small>
                {sourceLabel(m)} · {stages[m.status]}
                {m.status === 'open' && m.reply ? ' · 有草稿' : ''}
                {m.quoteId && ' · ' + m.quoteId}
              </small>
            </a>
          ))}
          {!visible.length && <p className="sub">{all.length ? '没有符合条件的消息' : '暂无消息'}</p>}
        </section>
        <section className="inbox-reading">
          {id && (
            <button
              className="link inbox-back"
              onClick={() => {
                reset()
                nav('inbox')
              }}
            >
              <ArrowLeft />
              消息列表
            </button>
          )}
          {current ? (
            <MessageBody
              {...props}
              m={current}
              key={current.id}
              jump={(msg) => {
                reset()
                nav('inbox/' + msg)
              }}
            />
          ) : (
            <div className="inbox-empty">
              <Tray size={32} />
              <h2>{id ? '找不到这条消息' : all.length ? '选择一条消息' : '从一条客户消息开始'}</h2>
              <p>
                {id || all.length
                  ? '可返回全部消息重新查找。'
                  : '录入微信、电话或邮件询价，核对客户后生成报价与回复。'}
              </p>
              {(id || !!all.length) && (
                <button
                  className="btn"
                  onClick={() => {
                    reset()
                    nav('inbox')
                  }}
                >
                  查看全部
                </button>
              )}
            </div>
          )}
        </section>
      </div>
    </>
  )
}
