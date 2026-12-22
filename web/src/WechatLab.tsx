import { useEffect, useMemo, useRef, useState } from 'react'
import { ArrowUpRight, MessageSquareText } from 'lucide-react'
import { api, nav, type Props } from './shared'
import type { InboxMessage } from './types'
import './wechat-lab.css'

type Draft = { text: string; id: string }
type Turn = { id: string; reply: boolean; at: string; text: string; sender: string }
function conversation(messages: InboxMessage[], customerId: string) {
  const turns: Turn[] = []
  for (const m of messages.slice().reverse()) {
    if (m.customerId !== customerId || m.channel !== 'wechat_lab') continue
    turns.push({ id: m.id, reply: false, at: m.createdAt, text: m.text, sender: m.sender || '模拟客户' })
    if (m.delivery === 'simulated' && m.reply && m.repliedAt) {
      turns.push({ id: m.id, reply: true, at: m.repliedAt, text: m.reply, sender: '客服 · 模拟回复' })
    }
  }
  return turns.sort((a, b) => Date.parse(a.at) - Date.parse(b.at))
}

export default function WechatLab({ s, reload }: Pick<Props, 's' | 'reload'>) {
  const [drafts, setDrafts] = useState<Record<string, Draft>>({})
  const [busy, work] = useState(false)
  const [newThread, split] = useState(false)
  const [error, fail] = useState('')
  const area = useRef<HTMLDivElement>(null)
  const requested = location.hash.split('/')[1]
  const latest = s.messages?.find((m) => m.channel === 'wechat_lab')
  const selected =
    s.customers.find((c) => c.id === requested) ||
    s.customers.find((c) => c.id === latest?.customerId) ||
    s.customers[0]
  const id = selected?.id
  const draft = drafts[id]
  const text = draft?.text || ''
  const turns = useMemo(() => conversation(s.messages || [], id), [s.messages, id])
  useEffect(() => {
    if (area.current) area.current.scrollTop = area.current.scrollHeight
  }, [id, turns.length])
  function edit(value: string) {
    fail('')
    setDrafts({ ...drafts, [id]: { text: value, id: '' } })
  }
  async function receive() {
    if (!s.demo || s.user.role !== 'demo' || busy || !id || !text.trim()) return
    const here = location.hash
    fail('')
    work(true)
    try {
      // Keep the request ID stable for retries of an unchanged message.
      const nonce = draft.id || crypto.getRandomValues(new Uint32Array(4)).join('-')
      if (!draft.id) setDrafts((prev) => ({ ...prev, [id]: { text, id: nonce } }))
      const m = await api<InboxMessage>('wechat-lab', {
        action: 'wechat_receive',
        customerId: id,
        text: text.trim(),
        externalId: nonce,
        newThread,
      })
      setDrafts((prev) => ({ ...prev, [id]: { text: '', id: '' } }))
      split(false)
      await reload()
      if (location.hash === here) nav('inbox/' + m.id)
    } catch (e) {
      fail((e as Error).message)
      await reload()
    } finally {
      work(false)
    }
  }
  return (
    <section className="panel wechat-lab" aria-label="微信客服模拟">
      <div className="wechat-lab-top">
        <div>
          <h2>
            <MessageSquareText size={19} />
            微信客服模拟
          </h2>
          <p>仅在演示工作区记录来信和回复，不连接微信，不对外发送。</p>
        </div>
        {selected ? (
          <select
            className="field"
            aria-label="模拟客户"
            disabled={busy}
            value={id}
            onChange={(e) => {
              fail('')
              split(false)
              nav('channels/' + e.target.value)
            }}
          >
            {s.customers.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}　{c.contact}
              </option>
            ))}
          </select>
        ) : (
          <a className="btn" href="#customers">
            先添加客户
          </a>
        )}
      </div>
      {selected && (
        <>
          <div className="wechat-lab-thread" role="log" aria-label="模拟会话" ref={area}>
            {!turns.length && <p>以客户身份发一条询价，再到消息中心核价并模拟回复。</p>}
            {turns.map((t) => (
              <div className={t.reply ? 'wechat-lab-answer' : ''} key={t.id + String(t.reply)}>
                <small>
                  {t.sender} · {t.at.slice(5, 16).replace('T', ' ')}
                </small>
                <a href={'#inbox/' + t.id} title="在消息中心查看">
                  <span>{t.text}</span>
                  <ArrowUpRight size={14} />
                </a>
              </div>
            ))}
          </div>
          <div className="wechat-lab-input">
            <textarea
              className="field"
              rows={3}
              aria-label="模拟客户消息"
              maxLength={3000}
              value={text}
              disabled={busy}
              placeholder="输入客户想问的商品、数量和规格…"
              onChange={(e) => edit(e.target.value)}
            />
            {error && (
              <div className="warning" role="alert">
                {error}
              </div>
            )}
            <div className="actions">
              <label>
                <input
                  type="checkbox"
                  checked={newThread}
                  disabled={busy}
                  onChange={(e) => split(e.target.checked)}
                />{' '}
                新开模拟会话
              </label>
              <button
                className="link"
                disabled={busy || !!text.trim()}
                onClick={() => edit('要一百个小号礼品盒白色的多少钱')}
              >
                填入示例询价
              </button>
              <button className="btn primary" disabled={busy || !text.trim()} onClick={receive}>
                {busy ? '录入中…' : '模拟客户来信'}
              </button>
            </div>
          </div>
        </>
      )}
    </section>
  )
}
