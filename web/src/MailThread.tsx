import { useEffect, useRef, useState } from 'react'
import { ArrowUpRight } from 'lucide-react'
import { api, type Props } from './shared'
import type { InboxMessage } from './types'
import type { MailPreview } from './MailImport'
import './mail-thread.css'

type SourceMail = MailPreview & { references?: string[]; proof?: string }
type Transcript = { ids: string[]; original?: string; trimmed?: boolean; restored?: boolean }

// The preview object is passed through the existing import form in memory.
// Only a signature from the current preview can label an edited excerpt as such.
export function previewSource(mail?: SourceMail) {
  return mail?.proof ? { original: mail.text, proof: mail.proof, references: mail.references } : undefined
}

function newPart(raw: string) {
  const lines = raw.split('\n')
  const at = lines.findIndex(
    (line, n) =>
      n > 0 &&
      /^\s*(?:>|-{2,}\s*(?:original message|forwarded message|原始邮件|原邮件|转发邮件)\s*-{2,}|on .+ wrote:\s*$|.{1,220}写道[：:]\s*$|发件人\s*[：:].*@)/i.test(
        line
      )
  )
  if (at <= 0) return ''
  return lines.slice(0, at).join('\n').trim()
}

export function MailExcerpt({
  original,
  text,
  busy,
  keep,
  change,
  preserve,
}: {
  original: string
  text: string
  busy: boolean
  keep: boolean
  change: (next: string) => void
  preserve: (v: boolean) => void
}) {
  const fresh = newPart(original)
  if (!fresh && original === text) return null
  return (
    <div className="mail-extra">
      {original === text ? (
        <>
          <small>可能含历史引用。分隔位置只供参考，请核对范围。</small>
          <button className="link" type="button" disabled={busy} onClick={() => change(fresh)}>
            只取本次来信
          </button>
        </>
      ) : (
        <>
          <small>只用编辑后的正文核价。请核对遗漏、引用和相对日期。</small>
          <button
            className="link"
            type="button"
            disabled={busy}
            onClick={() => {
              change(original)
              preserve(false)
            }}
          >
            恢复全文
          </button>
          <label>
            <input
              type="checkbox"
              role="switch"
              disabled={busy}
              checked={keep}
              onChange={(e) => preserve(e.target.checked)}
            />
            在工作区另存完整纯文本原文，以便日后回看
          </label>
        </>
      )}
    </div>
  )
}

const stamp = (date: string) => date.slice(0, 16).replace('T', ' ')

export default function MailThread({
  m,
  s,
  disabled,
  jump,
  choose,
}: {
  m: InboxMessage
  s: Props['s']
  disabled: boolean
  jump: (id: string) => void
  choose?: (id: string) => void
}) {
  const [data, show] = useState<Transcript>()
  const [error, fail] = useState('')
  const [epoch, retry] = useState(0)
  const list = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const controller = new AbortController()
    fail('')
    show(undefined)
    api<Transcript>('mail/thread?id=' + encodeURIComponent(m.id), undefined, undefined, controller.signal)
      .then((d) => {
        if (!controller.signal.aborted) show(d)
      })
      .catch(() => {
        if (!controller.signal.aborted) fail('暂时无法读取往来邮件。')
      })
    return () => controller.abort()
  }, [s.revision, m.id, epoch])
  useEffect(() => {
    const box = list.current
    const selected = box?.querySelector<HTMLElement>('[aria-current=step]')
    if (box && selected)
      box.scrollTop = selected.offsetTop - Math.max(0, (box.clientHeight - selected.offsetHeight) / 2)
  }, [data])
  if (error)
    return (
      <small>
        {error}
        <button className="link" onClick={() => retry((n) => n + 1)}>
          重新读取
        </button>
      </small>
    )
  if (!data) return <small>正在核对往来邮件…</small>
  const byID = new Map((s.messages || []).map((row) => [row.id, row]))
  const rows = data.ids
    .map((id) => byID.get(id))
    .filter(
      (row): row is InboxMessage =>
        !!row &&
        row.customerId === m.customerId &&
        row.channel === 'email' &&
        row.sender?.toLowerCase() === m.sender?.toLowerCase()
    )
  if (rows.length < 2 && !data.trimmed && !data.restored) return null
  return (
    <section className="mail-thread" aria-label="往来邮件">
      {data.trimmed &&
        (data.original ? (
          <details className="mail-original">
            <summary>查看核对前的纯文本原文</summary>
            <p>{data.original}</p>
          </details>
        ) : (
          <small>入库前已编辑，未另存原文。</small>
        ))}
      {data.restored && <small>备份中的历史记录，不连接原邮箱。</small>}
      {rows.length > 1 && (
        <>
          <div className="mail-caption">
            <b>往来邮件 · {rows.length} 封</b>
            <small>依据回复头关联 · 仅本封核对后的正文参与解析</small>
          </div>
          <div className="mail-turns" ref={list}>
            {rows.map((row) => {
              const current = m.id === row.id
              const quote = s.quotes.find((q) => q.id === row.quoteId && q.customerId === m.customerId)
              const selectable =
                choose &&
                !current &&
                quote &&
                quote.version === row.version &&
                quote.status !== 'won' &&
                quote.status !== 'lost'
              return (
                <article key={row.id} aria-current={current ? 'step' : undefined}>
                  <div className="mail-turn-head">
                    <time>{stamp(row.sentAt || row.createdAt)}</time>
                    <strong>{row.subject || '无主题'}</strong>
                    {current ? (
                      <small>当前邮件</small>
                    ) : (
                      <button className="link" disabled={disabled} onClick={() => jump(row.id)}>
                        定位来信
                        <ArrowUpRight size={13} />
                      </button>
                    )}
                  </div>
                  <p>{row.text}</p>
                  {row.status === 'replied' && row.reply && (
                    <div className="mail-response">
                      <small>
                        我方回复 ·{' '}
                        {row.delivery === 'accepted'
                          ? 'SMTP 已受理'
                          : row.delivery === 'verified'
                            ? '人工核实'
                            : '已登记'}{' '}
                        {row.repliedAt && stamp(row.repliedAt)}
                      </small>
                      <p>{row.reply}</p>
                    </div>
                  )}
                  {quote && (
                    <div className="mail-quote">
                      <a href={'#quote/' + quote.id}>
                        {quote.id} · V{row.version}
                        {quote.version !== row.version && '（现为 V' + quote.version + '）'}
                      </a>
                      {selectable && (
                        <button className="link" disabled={disabled} onClick={() => choose(quote.id)}>
                          选作原报价
                        </button>
                      )}
                    </div>
                  )}
                </article>
              )
            })}
          </div>
          {disabled && <small>请先保存草稿或等待当前操作结束，再切换来信。</small>}
        </>
      )}
    </section>
  )
}
