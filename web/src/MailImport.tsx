import { useEffect, useRef, useState } from 'react'
import { ArrowRight, FileInput, Paperclip, RefreshCw } from 'lucide-react'
import { api, ApiError, Modal } from './shared'
import './mail.css'

export type MailPreview = {
  previewId?: string
  sender: string
  name: string
  subject: string
  text: string
  sentAt: string
  externalId: string
  attachments: number
}

type Props = { onClose: () => void; onImport: (mail: MailPreview) => void }

export default function MailImport({ onClose, onImport }: Props) {
  const input = useRef<HTMLInputElement>(null)
  const pending = useRef<AbortController | null>(null)
  const [mail, preview] = useState<MailPreview>()
  const [busy, loading] = useState(false)
  const [error, report] = useState('')
  const [retry, retain] = useState<File>()
  useEffect(() => () => pending.current?.abort(), [])

  async function inspect(file: File) {
    if (pending.current) return
    report('')
    preview(undefined)
    retain(undefined)
    if (!/\.eml$/i.test(file.name) || !file.size || file.size > 2 * 1024 * 1024) {
      report('请选择非空且不超过 2 MB 的 .eml 文件。')
      return
    }
    loading(true)
    const controller = new AbortController()
    pending.current = controller
    try {
      let previewId = ''
      const value = await api<MailPreview>(
        'mail/preview',
        file,
        (id) => {
          previewId = id
        },
        controller.signal
      )
      preview({ ...value, previewId })
    } catch (e) {
      if (controller.signal.aborted) return
      if (!(e instanceof ApiError) || e.status >= 500) retain(file)
      report(e instanceof ApiError ? e.message : '未能连接本地服务，请检查后重试。')
    } finally {
      pending.current = null
      if (!controller.signal.aborted) loading(false)
    }
  }

  return (
    <Modal title="导入邮件" close={onClose}>
      <section className="mail-import" aria-busy={busy}>
        <input
          hidden
          ref={input}
          type="file"
          aria-label="选择 EML 文件"
          accept=".eml,message/rfc822"
          onChange={(e) => {
            const file = e.target.files?.[0]
            e.target.value = ''
            if (file) void inspect(file)
          }}
        />
        {mail ? (
          <>
            <article>
              <h3>{mail.subject || '无主题'}</h3>
              <div className="mail-sender">
                {mail.name && <b>{mail.name}</b>}
                <bdi dir="ltr">{mail.sender}</bdi>
              </div>
              <small>
                {mail.sentAt ? mail.sentAt.slice(0, 16).replace('T', ' ') + ' · 北京时间' : '邮件未注明时间'}
                {mail.attachments > 0 && (
                  <span>
                    <Paperclip /> 已跳过 {mail.attachments} 个附件或其他分段
                  </span>
                )}
              </small>
              <div className="mail-text" tabIndex={0} aria-label="邮件纯文本正文">
                {mail.text}
              </div>
            </article>
            <small>发件人信息来自邮件，身份未经验证。请核对邮箱和询价内容，再选择客户。</small>
          </>
        ) : (
          <button className="mail-picker" disabled={busy} onClick={() => input.current?.click()}>
            <FileInput />
            <strong>{busy ? '正在读取邮件…' : '选择邮件文件'}</strong>
            <small>支持单封 .eml 文件，最大 2 MB</small>
          </button>
        )}
        {error && <div role="alert">{error}</div>}
        {!mail && <small>仅在本机预览 UTF-8 纯文本，跳过附件和 HTML。预览不会创建报价或发送邮件。</small>}
        <div className="actions">
          {mail ? (
            <>
              <button className="btn" onClick={() => input.current?.click()}>
                重新选择
              </button>
              <button className="btn primary" onClick={() => onImport(mail)}>
                选择客户 <ArrowRight />
              </button>
            </>
          ) : (
            <>
              <button className="btn" onClick={onClose}>
                取消
              </button>
              {retry && (
                <button className="btn primary" onClick={() => void inspect(retry)}>
                  <RefreshCw /> 重试
                </button>
              )}
            </>
          )}
        </div>
      </section>
    </Modal>
  )
}

const utf8 = new TextEncoder()
function base64(text: string) {
  return btoa(String.fromCharCode(...utf8.encode(text)))
}

// Fold encoded words between code points. Each word is at most 68 ASCII
// characters, leaving room for "Subject: " before the first one.
function encodeSubject(subject: string) {
  const words: string[] = []
  let chunk = ''
  for (const char of subject) {
    if (utf8.encode(chunk + char).length > 42) {
      words.push(chunk)
      chunk = ''
    }
    chunk += char
  }
  words.push(chunk)
  return words.map((word) => '=?UTF-8?B?' + base64(word) + '?=').join('\r\n ')
}

// Create an unsent file only. The user chooses a sending account in their mail
// client. A single literal recipient and encoded subject prevent extra headers.
export function makeMailDraft(to: string, subject: string, text: string): Blob {
  const [local, domain] = to.split('@')
  if (
    to.length > 254 ||
    !/^[A-Za-z0-9.!#$%&'*+/=?^_`{|}~-]+@[A-Za-z0-9.-]+$/.test(to) ||
    to.includes('..') ||
    local.length > 64 ||
    local.startsWith('.') ||
    local.endsWith('.') ||
    !domain.includes('.') ||
    domain.split('.').some((part) => !part || part.length > 63 || part.startsWith('-') || part.endsWith('-'))
  )
    throw new Error('请核对收件人邮箱，草稿仅支持一个有效地址。')
  if (/[\p{Cc}\p{Bidi_Control}]/u.test(subject) || [...subject].length > 200)
    throw new Error('请使用不含换行的主题，最多 200 字。')
  const body = text.replace(/\r\n?|\n/g, '\r\n')
  if (!body.trim() || utf8.encode(body).length > 30000) throw new Error('请填写回复正文，最多 30,000 字节。')
  const lines = [
    'X-Unsent: 1',
    'To: ' + to,
    'Subject: ' + encodeSubject(subject.trim() || '询价回复'),
    'MIME-Version: 1.0',
    'Content-Type: text/plain; charset=UTF-8',
    'Content-Transfer-Encoding: base64',
    '',
    ...base64(body).match(/.{1,76}/g)!,
    '',
  ]
  return new Blob([lines.join('\r\n')], { type: 'message/rfc822' })
}
