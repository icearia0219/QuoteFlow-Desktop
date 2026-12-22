import { useState } from 'react'
import type { InboxMessage } from './types'
import { api, Modal, type Props } from './shared'
type Input = Pick<Props, 'notify' | 'reload'> & {
  m: InboxMessage
  admin: boolean
  disabled: boolean
}

export default function Delivery({ m, admin, disabled, notify, reload }: Input) {
  const [open, show] = useState(false),
    [checked, check] = useState(false)
  const [busy, work] = useState(false),
    [error, fail] = useState('')
  const pending = m.delivery === 'sending' || m.delivery === 'unknown'
  const title = m.channel === 'email' ? '发送邮件' : '发送微信客服消息'
  if (!m.connected || (m.channel !== 'email' && m.channel !== 'wecom')) return null
  async function submit(received?: boolean) {
    if (busy || !checked || disabled) return
    work(true)
    fail('')
    try {
      await api('channels', {
        action: pending ? 'resolve' : 'deliver',
        id: m.id,
        revision: m.revision,
        text: m.reply,
        confirmed: true,
        received,
      })
      notify(pending ? '已登记人工核对结果' : '已提交，平台已受理')
      show(false)
    } catch (e) {
      fail((e as Error).message)
      notify((e as Error).message)
      show(false)
    } finally {
      await reload()
      work(false)
      check(false)
    }
  }
  return (
    <div className="inbox-origin">
      <strong>
        {m.channel === 'email' ? '邮件' : '微信客服'} · {m.sender}
      </strong>
      {m.delivery === 'accepted' && <p>{'平台已受理，尚无送达或已读回执。'}</p>}
      {m.delivery === 'verified' && <p>已人工核实发送记录。</p>}
      {pending && (
        <p className="warning">
          发送中或结果不明，请先核对平台记录，不要重复发送。若服务已中断，2 分钟后可人工处理。
        </p>
      )}
      {m.delivery === 'rejected' && <p>上次未提交成功。请核对收件人和渠道设置。</p>}
      {m.sendId && <small>本次编号 {m.sendId}</small>}
      {m.status === 'open' && admin ? (
        <>
          {!pending && <small>先保存草稿，再核对并发送。草稿不会自动发出。</small>}
          <button
            className="btn"
            disabled={disabled || !m.reply || busy}
            onClick={() => {
              show(true)
              check(false)
              fail('')
            }}
          >
            {pending ? '核对发送结果' : title}
          </button>
        </>
      ) : m.status === 'open' ? (
        <small>由团队管理员核对并发送。</small>
      ) : null}
      {error && (
        <div className="warning" role="alert">
          {error}
        </div>
      )}
      {open && (
        <Modal
          title={pending ? '核对发送结果' : title}
          close={() => {
            if (!busy) show(false)
          }}
        >
          <h3>收件人　{m.sender}</h3>
          {m.subject && <small>主题　{m.subject}</small>}
          <div className="inbox-text">{m.reply}</div>
          <label className="inline">
            <input type="checkbox" checked={checked} onChange={(e) => check(e.target.checked)} />
            {pending ? '我已核实外部渠道的发送记录' : '我已确认收件人和正文，同意立即对外发送'}
          </label>
          <div className="actions">
            {pending && (
              <button className="btn" disabled={!checked || disabled || busy} onClick={() => submit(false)}>
                核实未提交
              </button>
            )}
            <button
              className="btn primary"
              disabled={!checked || disabled || busy}
              onClick={() => submit(pending ? true : undefined)}
            >
              {busy ? '处理中…' : pending ? '核实已提交' : '确认发送'}
            </button>
          </div>
        </Modal>
      )}
    </div>
  )
}

// The demo has its own command and never calls the provider delivery endpoint.
export function SimulatedReply({ m, disabled, notify, reload }: Omit<Input, 'admin'>) {
  const [open, show] = useState(false)
  const [checked, check] = useState(false)
  const [busy, work] = useState(false)
  const [error, fail] = useState('')
  if (m.channel !== 'wechat_lab' || m.connected || m.status !== 'open') return null
  async function submit() {
    if (!checked || busy || disabled || !m.reply) return
    work(true)
    try {
      await api<InboxMessage>('wechat-lab', {
        action: 'wechat_reply',
        id: m.id,
        revision: m.revision,
        reply: m.reply,
        confirmed: true,
      })
      notify('已写入模拟会话，未对外发送')
      show(false)
    } catch (e) {
      fail((e as Error).message)
    } finally {
      await reload()
      work(false)
    }
  }
  return (
    <>
      <button
        className="btn primary"
        disabled={disabled || !m.reply || busy}
        onClick={() => {
          show(true)
          check(false)
          fail('')
        }}
      >
        模拟回复
      </button>
      {open && (
        <Modal
          title="核对模拟回复"
          close={() => {
            if (!busy) show(false)
          }}
        >
          <h3>模拟客户　{m.sender}</h3>
          <div className="inbox-text">{m.reply}</div>
          <label className="inline">
            <input
              type="checkbox"
              checked={checked}
              disabled={busy}
              onChange={(e) => check(e.target.checked)}
            />
            我已核对回复，仅写入本机会话，不对外发送
          </label>
          {error && (
            <div className="warning" role="alert">
              {error}
            </div>
          )}
          <div className="end">
            <button className="btn" disabled={busy} onClick={() => show(false)}>
              取消
            </button>
            <button className="btn primary" disabled={!checked || busy || disabled} onClick={submit}>
              {busy ? '记录中…' : '确认模拟回复'}
            </button>
          </div>
        </Modal>
      )}
    </>
  )
}
