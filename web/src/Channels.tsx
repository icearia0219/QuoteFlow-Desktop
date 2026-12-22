import { useEffect, useState } from 'react'
import { ArrowLeft, ChevronRight, Copy, Inbox, Mail, MessageSquareText, RefreshCw } from 'lucide-react'
import { api, Modal, nav, type Props } from './shared'
import WechatLab from './WechatLab'
import { addressMatches } from './customerEmail'
import { MailExcerpt } from './MailThread'
import './channels.css'

type Kind = 'email' | 'wecom'
type Channel = {
  kind: Kind
  name: string
  configured: boolean
  reason: string
  account?: string
  lastSync?: string
  skipped: number
  waiting: number
}
type Incoming = {
  id: string
  kind: Kind
  sender: string
  subject?: string
  sentAt?: string
  text: string
}
type Overview = {
  teamId: string
  admin: boolean
  demo: boolean
  channels: Channel[]
  pending: Incoming[] | null
}
const config = {
  email: {
    icon: Mail,
    scope: '首次同步收件箱最近 10 封邮件，只读取纯文本。',
    fields: [
      ['MAIL_ADDRESS', '收发邮箱地址'],
      ['MAIL_USERNAME', '登录名，选填'],
      ['MAIL_PASSWORD', '邮箱授权码'],
      ['MAIL_IMAP', '收信服务器和端口，通常为 993'],
      ['MAIL_SMTP', '发信服务器和端口，通常为 465'],
    ],
  },
  wecom: {
    icon: MessageSquareText,
    scope: '首次同步最近 3 天内的微信客服文本消息。',
    fields: [
      ['WECOM_CORP_ID', '企业 ID'],
      ['WECOM_SECRET', '已授权微信客服的自建应用密钥'],
      ['WECOM_OPEN_KFID', '客服账号 ID'],
    ],
  },
}

const stamp = (at: string) => at.slice(0, 16).replace('T', ' ')

function Instructions({ kind, personal }: { kind: Kind; personal?: boolean }) {
  return (
    <details className="channels-guide">
      <summary>配置说明</summary>
      <p>
        {personal ? '可在本机设置以下环境变量' : '请由正式团队的管理员在后端设置以下环境变量'}
        ，重启服务后刷新本页。密钥请留在服务端。
      </p>
      {kind === 'email' && (
        <p>
          QQ 邮箱或腾讯企业邮可用本机向导。先复制本页{personal ? '工作区' : '团队'} ID，开启 IMAP/SMTP
          并生成授权码。退出桌面验收版，双击同目录的「连接QQ邮箱.cmd」，按提示输入。首次同步建议用专用测试邮箱。手动配置时填写主机名和端口，仅支持隐式
          TLS。
        </p>
      )}
      {kind === 'wecom' && <p>请先授权自建应用通过 API 管理目标客服账号，并检查企业可信 IP 设置。</p>}
      <dl>
        <div>
          <dt>QUOTEFLOW_CHANNEL_TEAM</dt>
          <dd>{personal ? '本页工作区 ID' : '正式团队的团队 ID'}</dd>
        </div>
        {config[kind].fields.map(([key, label]) => (
          <div key={key}>
            <dt>QUOTEFLOW_{key}</dt>
            <dd>{label}</dd>
          </div>
        ))}
      </dl>
    </details>
  )
}

function Review({
  item,
  name,
  customers,
  close,
  done,
}: {
  item: Incoming
  name: string
  customers: Props['s']['customers']
  close: () => void
  done: (messageId?: string) => void
}) {
  const [customerId, choose] = useState('')
  const [text, edit] = useState(item.text)
  const [keepOriginal, keep] = useState(false)
  const suggestions = item.kind === 'email' ? addressMatches(customers, item.sender) : []
  const [confirmed, confirm] = useState(false)
  const [ignoring, ignore] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, fail] = useState('')
  const ready = confirmed && customers.some((c) => c.id === customerId) && !!text.trim()
  async function save() {
    if (busy || (!ignoring && !ready)) return
    setBusy(true)
    fail('')
    try {
      if (ignoring) {
        await api('channels', { action: 'ignore', id: item.id, confirmed: true })
        done()
      } else {
        const result = await api<{ messageId: string }>('channels', {
          action: 'assign',
          id: item.id,
          customerId,
          text: text.trim(),
          keepOriginal: (item.kind === 'email' && keepOriginal && text.trim() !== item.text) || undefined,
          confirmed: true,
        })
        done(result.messageId)
      }
    } catch (e) {
      fail((e as Error).message)
      setBusy(false)
    }
  }
  function switchMode() {
    ignore(!ignoring)
    fail('')
  }
  return (
    <Modal title={ignoring ? '忽略这条消息？' : '核对消息'} close={() => !busy && close()}>
      <div className="channels-review stack" aria-busy={busy}>
        <div className="channels-source">
          <small>
            {name} · {item.sentAt ? stamp(item.sentAt) : '发送时间未知'}
          </small>
          <div>
            发件人　<bdi>{item.sender}</bdi>
          </div>
          {item.subject && (
            <strong>
              <bdi>{item.subject}</bdi>
            </strong>
          )}
        </div>
        {ignoring ? (
          <p>消息将从待认领列表移除，不会录入任何客户名下。此操作无法在本页撤销。</p>
        ) : (
          <>
            {suggestions.length > 0 && (
              <div className="actions">
                <small>
                  {suggestions.length > 1 ? '多个客户使用此邮箱，请核对归属' : '档案邮箱匹配，请核对'}
                </small>
                {suggestions.map((c) => (
                  <button
                    type="button"
                    className="link"
                    disabled={busy}
                    key={c.id}
                    onClick={() => {
                      choose(c.id)
                      confirm(false)
                    }}
                  >
                    {c.name}
                  </button>
                ))}
              </div>
            )}
            <label>
              归属客户
              <select
                aria-label="归属客户"
                className="field"
                value={customerId}
                disabled={busy}
                onChange={(e) => {
                  choose(e.target.value)
                  confirm(false)
                }}
              >
                <option value="">请选择客户</option>
                {customers.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}　{c.contact}
                  </option>
                ))}
              </select>
            </label>
            {!customers.length && (
              <a className="link" href="#customers">
                还没有客户，前往添加
              </a>
            )}
            <div>
              <label>
                消息正文
                <textarea
                  aria-label="消息正文"
                  className="field"
                  rows={5}
                  value={text}
                  disabled={busy}
                  onChange={(e) => {
                    edit(e.target.value)
                    confirm(false)
                  }}
                />
              </label>
              <small>请删除签名和历史引用，按发送时间将“昨天”等相对时间改为明确日期。</small>
              {item.kind === 'email' && (
                <MailExcerpt
                  original={item.text}
                  text={text}
                  busy={busy}
                  keep={keepOriginal}
                  change={(next) => {
                    edit(next)
                    confirm(false)
                    keep(false)
                  }}
                  preserve={(v) => {
                    keep(v)
                    confirm(false)
                  }}
                />
              )}
              {text !== item.text && (
                <details>
                  <summary>对照原文</summary>
                  <div className="channels-original">{item.text}</div>
                </details>
              )}
            </div>
            <label className="inline">
              <input
                type="checkbox"
                disabled={busy}
                checked={confirmed}
                onChange={(e) => confirm(e.target.checked)}
              />
              我已核对发件人、归属客户和消息正文
            </label>
          </>
        )}
        {error && (
          <div role="alert" className="warning">
            {error}
          </div>
        )}
        <div className="actions">
          <button className="link" disabled={busy} onClick={switchMode}>
            {ignoring ? '返回核对' : '忽略消息'}
          </button>
          <button className="btn primary" disabled={busy || (!ignoring && !ready)} onClick={save}>
            {busy ? '提交中…' : ignoring ? '确认忽略' : '确认入库'}
          </button>
        </div>
      </div>
    </Modal>
  )
}

export default function Channels({ s, notify, reload }: Props) {
  const idLabel = s.user.personal ? '工作区 ID' : '团队 ID'
  const [data, setData] = useState<Overview>()
  const [epoch, refresh] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, fail] = useState('')
  const [syncing, setSyncing] = useState<Kind>()
  const [syncError, setSyncError] = useState('')
  const [selected, select] = useState<Incoming>()
  const canManage = data?.admin && !data.demo && s.user.role === 'admin' && s.user.teamId === data.teamId
  const pending = data?.pending ?? []
  const disabled = loading || !!syncing || !!error
  const name = (kind: Kind) => data?.channels.find((c) => c.kind === kind)?.name || ''
  function update() {
    setLoading(true)
    if (s.demo) void reload()
    refresh((n) => n + 1)
  }
  useEffect(() => {
    const ctrl = new AbortController()
    api<Overview>('channels', undefined, undefined, ctrl.signal)
      .then((result) => {
        setData(result)
        fail('')
      })
      .catch((e) => {
        if (!ctrl.signal.aborted) fail((e as Error).message)
      })
      .finally(() => {
        if (!ctrl.signal.aborted) setLoading(false)
      })
    return () => ctrl.abort()
  }, [epoch])

  async function copyTeam() {
    if (!data) return
    try {
      await navigator.clipboard.writeText(data.teamId)
      notify(idLabel + ' 已复制')
    } catch {
      notify('无法访问剪贴板，请选中' + idLabel + ' 手动复制')
    }
  }
  async function sync(channel: Channel) {
    if (!canManage || disabled || !channel.configured) return
    setSyncing(channel.kind)
    setSyncError('')
    try {
      const { added, skipped } = await api<{ added: number; skipped: number }>('channels', {
        action: 'sync',
        kind: channel.kind,
      })
      notify(channel.name + '同步完成，新增 ' + added + ' 条，跳过 ' + skipped + ' 条')
      update()
    } catch (e) {
      setSyncError((e as Error).message)
    } finally {
      setSyncing(undefined)
    }
  }
  async function done(messageId?: string) {
    select(undefined)
    if (messageId) {
      setLoading(true)
      await reload()
      if (location.hash === '#channels') nav('inbox/' + messageId)
    } else {
      notify('已忽略消息')
      update()
    }
  }
  return (
    <div className="channels">
      <div className="heading">
        <div className="titleline">
          <a href="#inbox" className="icon" aria-label="返回消息中心" title="返回消息中心">
            <ArrowLeft />
          </a>
          <h1>渠道接入</h1>
        </div>
        <div className="actions">
          <a className="btn" href="#inbox/mail">
            往来邮件
          </a>
          <button className="btn" disabled={loading || !!syncing} onClick={update}>
            <RefreshCw />
            {loading ? '刷新中…' : error ? '重试' : '刷新状态'}
          </button>
        </div>
      </div>
      {s.demo && s.user.role === 'demo' && <WechatLab s={s} reload={reload} />}
      {error && (
        <div className="warning" role="alert">
          {data && '当前状态可能过期。'}
          {error}
        </div>
      )}
      {data && (
        <>
          <section className="panel" aria-label="渠道状态">
            <div className="channels-team">
              <span>{idLabel}</span>
              <code>{data.teamId}</code>
              <button
                className="icon"
                aria-label={'复制' + idLabel}
                title={'复制' + idLabel}
                onClick={copyTeam}
              >
                <Copy />
              </button>
            </div>
            {!canManage && (
              <p className="channels-note">
                {data.demo
                  ? '演示工作区不连接真实渠道。请注册个人工作区或使用团队管理员账号配置并同步消息。'
                  : '仅正式团队管理员可以配置渠道、同步和认领消息。'}
              </p>
            )}
            {data.channels.map((channel) => {
              const { icon: Icon, scope } = config[channel.kind]
              const running = syncing === channel.kind
              return (
                <div className="channels-row" key={channel.kind}>
                  <div className="channels-info">
                    <h2>
                      <Icon size={19} />
                      {channel.name}
                      {(canManage || data.demo) && <span>{channel.configured ? '已配置' : '未配置'}</span>}
                    </h2>
                    {canManage && channel.account && <bdi>{channel.account}</bdi>}
                    {canManage && channel.reason && <p>{channel.reason}</p>}
                    <p>{scope}</p>
                    {canManage && channel.configured && (
                      <p className="channels-stats">
                        <span>{channel.lastSync ? '上次同步 ' + stamp(channel.lastSync) : '尚未同步'}</span>
                        <span>
                          {channel.lastSync && '跳过 ' + channel.skipped + ' 条 · '}
                          待认领 {channel.waiting} 条
                        </span>
                      </p>
                    )}
                  </div>
                  <button
                    className="btn primary"
                    disabled={!canManage || disabled || !channel.configured}
                    onClick={() => sync(channel)}
                  >
                    {running ? '同步中…' : '同步' + channel.name}
                  </button>
                  <Instructions kind={channel.kind} personal={s.user.personal} />
                </div>
              )
            })}
            {syncError && (
              <div className="warning" role="alert">
                {syncError}
              </div>
            )}
          </section>
          {canManage && (
            <section className="channels-queue" aria-label="待认领">
              <h2>
                待认领 <small>{pending.length}</small>
              </h2>
              <div className="panel">
                {!pending.length && (
                  <div className="channels-empty">
                    <Inbox size={22} />
                    暂无待认领消息<p>同步后，请先核对发件人和正文，再将消息录入对应客户名下。</p>
                  </div>
                )}
                {pending.map((item) => (
                  <button
                    key={item.id}
                    className="channels-item"
                    disabled={disabled || !data.channels.some((c) => c.kind === item.kind && c.configured)}
                    onClick={() => select(item)}
                  >
                    <span className="channels-preview">
                      <small>
                        {name(item.kind)} · <bdi>{item.sender}</bdi>
                      </small>
                      {item.subject && (
                        <strong>
                          <bdi>{item.subject}</bdi>
                        </strong>
                      )}
                      <span>{item.text}</span>
                    </span>
                    <small>{item.sentAt ? stamp(item.sentAt) : '发送时间未知'}</small>
                    <ChevronRight size={17} />
                  </button>
                ))}
              </div>
            </section>
          )}
          {canManage && selected && (
            <Review
              item={selected}
              name={name(selected.kind)}
              customers={s.customers}
              close={() => select(undefined)}
              done={done}
            />
          )}
        </>
      )}
    </div>
  )
}
