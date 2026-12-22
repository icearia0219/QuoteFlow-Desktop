import { useRef, useState } from 'react'
import { api, downloadBlob, RunLink } from './shared'
import { newCredentialsError, passwordHint, usernameHint } from './credentials'
import './personal-backup.css'
type Summary = {
  at: string
  customers: number
  products: number
  quotes: number
  orders: number
  messages: number
  traceId: string
  check: string
  archive?: string
  username?: string
}
export default function PersonalBackup({ reload }: { reload: () => Promise<void> }) {
  const file = useRef<HTMLInputElement>(null)
  const [busy, run] = useState(false)
  const [problem, fail] = useState('')
  const [done, setDone] = useState('')
  const [archive, keep] = useState('')
  const [summary, show] = useState<Summary>()
  async function act(task: 'export' | 'preview' | 'restore', form?: HTMLFormElement, selected?: File) {
    if (busy) return
    run(true)
    fail('')
    setDone('')
    try {
      let data = archive
      if (task !== 'restore') {
        show(undefined)
        keep('')
        data = ''
      }
      if (selected) {
        if (selected.size > 45 * 1024 * 1024) throw Error('文件过大，请选择 45 MB 以内的 QuoteFlow 备份。')
        data = await selected.text()
        if (!data.startsWith('QF1.')) throw Error('请选择由个人工作区导出的 .qfb 文件。')
      }
      const fields = form ? new FormData(form) : undefined
      const username = String(fields?.get('account') || '').trim()
      const password = String(fields?.get('password') || '')
      const problem = form && newCredentialsError(username, password)
      if (problem) throw Error(problem)
      if (form && password !== fields?.get('again')) throw Error('两次密码输入不一致。')
      const result = await api<Summary>('personal/backup', {
        action: task,
        archive: data,
        check: summary?.check,
        username,
        password,
      })
      const { archive: payload, ...info } = result
      if (task === 'export' && payload) {
        downloadBlob(
          new Blob([payload], { type: 'application/octet-stream' }),
          'QuoteFlow-' + info.at.replace(/[^0-9]/g, '').slice(0, 14) + '.qfb'
        )
        setDone('已生成加密备份，请在下载目录确认保存。')
      } else if (task === 'preview') {
        keep(data)
      } else if (task === 'restore') {
        keep('')
        form?.reset()
        setDone('已创建副本。退出后使用新账号 ' + result.username + ' 登录，原工作区保留。')
        void reload()
      }
      show(info)
    } catch (e) {
      fail((e as Error).message)
    } finally {
      run(false)
      if (file.current) file.current.value = ''
    }
  }
  return (
    <section className="panel pad settings personal-backup" aria-label="个人备份">
      <h2>备份与恢复</h2>
      <p>
        备份商品、客户、聊天、偏好、报价、订单及库存。文件仅能由本机原账号打开，请保留原账号和数据目录。恢复会新建独立副本。
      </p>
      <div className="actions">
        <button className="btn" disabled={busy} onClick={() => act('export')}>
          下载加密备份
        </button>
        <button className="btn" disabled={busy} onClick={() => file.current?.click()}>
          从备份恢复
        </button>
        <input
          type="file"
          ref={file}
          hidden
          aria-label="选择个人备份"
          accept=".qfb"
          disabled={busy}
          onChange={(e) => {
            const f = e.target.files?.[0]
            if (f) void act('preview', undefined, f)
          }}
        />
      </div>
      {summary && (
        <p>
          快照时间 {new Date(summary.at).toLocaleString()} · {summary.customers} 位客户 · {summary.products}{' '}
          种商品 · {summary.quotes} 份报价 · {summary.orders} 笔订单 · {summary.messages} 条来信　
          <RunLink id={summary.traceId} />
        </p>
      )}
      {archive && (
        <form
          onSubmit={(e) => {
            e.preventDefault()
            void act('restore', e.currentTarget)
          }}
          autoComplete="off"
        >
          <p>副本不继承密钥、技术日志或渠道连接。原访客链接在副本中失效，聊天作为历史保留。</p>
          <div className="personal-fields">
            <label>
              副本账号
              <input
                required
                className="field"
                name="account"
                autoComplete="username"
                autoCapitalize="none"
                spellCheck={false}
                placeholder={usernameHint}
              />
            </label>
            <label>
              副本密码
              <input
                required
                autoComplete="new-password"
                className="field"
                name="password"
                type="password"
                placeholder={passwordHint}
              />
            </label>
            <label>
              再次输入密码
              <input required autoComplete="new-password" className="field" type="password" name="again" />
            </label>
          </div>
          <div className="actions">
            <button className="btn primary" disabled={busy}>
              确认恢复为新账号
            </button>
            <button
              className="link"
              type="button"
              disabled={busy}
              onClick={() => {
                keep('')
                show(undefined)
                fail('')
              }}
            >
              取消
            </button>
          </div>
        </form>
      )}
      {problem && (
        <p role="alert" className="warning">
          {problem}
        </p>
      )}
      {(done || busy) && <p role="status">{busy ? '正在处理备份…' : done}</p>}
    </section>
  )
}
