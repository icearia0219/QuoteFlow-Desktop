import { useEffect, useState } from 'react'
import { api } from './shared'
import { ArrowUpRight, Check, Search } from 'lucide-react'
import type { Customer, InboxMessage } from './types'
import './preferences.css'

type Preference = {
  id: string
  label: string
  status: 'pending' | 'confirmed' | 'temporary'
  revision: number
  messageId?: string
  source?: string
  origin?: { id: string; room?: string; channel: InboxMessage['channel']; at: string }
  linkId?: string
  linkRevision?: number
  linkedBy?: string
  linkedAt?: string
  scope?: string
  canOnce?: boolean
  conflict?: string
  updatedBy?: string
  updatedAt?: string
  expiresOn?: string
  prior?: Preference
}
type Preferences = { items: Preference[] | null; canEdit: boolean; choices: string[] }

export function PreferencePanel(props: {
  customer: Customer
  compact?: boolean
  messages?: InboxMessage[]
  readOnly?: boolean
  pinned?: string
  reload: () => Promise<void>
  version?: number
  onChange?: () => void
}) {
  return <PreferenceList key={props.customer.id} {...props} />
}

function PreferenceList({
  customer,
  compact,
  messages,
  readOnly,
  pinned,
  reload,
  version,
  onChange,
}: Parameters<typeof PreferencePanel>[0]) {
  const [data, setData] = useState<Preferences>()
  const [error, fail] = useState('')
  const [busy, setBusy] = useState(false)
  const [expanded, expand] = useState(false)
  const [label, choose] = useState('')
  const [epoch, refresh] = useState(0)
  const [notice, announce] = useState('')
  const [linking, setLinking] = useState('')
  const [durations, setDurations] = useState<Record<string, number>>({})
  function duration(id: string) {
    return (
      <select
        className="pref-duration"
        aria-label="记忆有效期"
        value={durations[id] || 0}
        disabled={busy}
        onChange={(e) => setDurations({ ...durations, [id]: Number(e.target.value) })}
      >
        <option value="0">长期</option>
        <option value="30">30 天</option>
      </select>
    )
  }
  useEffect(() => {
    const ctrl = new AbortController()
    api<Preferences>(
      'preferences?customerId=' + encodeURIComponent(customer.id),
      undefined,
      undefined,
      ctrl.signal
    )
      .then((d) => {
        if (!ctrl.signal.aborted) setData(d)
      })
      .catch((e) => {
        if (!ctrl.signal.aborted) fail(e.message)
      })
    return () => ctrl.abort()
  }, [customer.id, epoch, version])
  async function change(action: string, item?: Preference, source?: InboxMessage) {
    if (busy || !data?.canEdit || readOnly) return
    const days = ['confirm', 'create', 'replace', 'override'].includes(action)
      ? durations[item?.id || 'manual'] || 0
      : undefined
    const period = days ? '30 天' : '长期'
    if (action === 'unlink_source' && !window.confirm('解除与这条来信的关联？客户偏好和原消息都会保留。'))
      return
    if (action === 'forget' && !window.confirm('忘记这条偏好？以后拟稿不再使用，已经发送的回复不会改变。'))
      return
    if (
      action === 'replace' &&
      !window.confirm(
        '将「' +
          item?.conflict +
          '」替换为「' +
          item?.label +
          '」？\n' +
          item?.scope +
          ' · ' +
          period +
          (days ? '。到期后不会自动恢复原偏好。' : '。')
      )
    )
      return
    if (
      action === 'override' &&
      !window.confirm(
        '在「' +
          item?.scope +
          '」中采用「' +
          item?.label +
          '」？\n有效期为' +
          period +
          '，其他会话仍然遵循客户通用偏好。'
      )
    )
      return
    if (
      action === 'undo_replace' &&
      !window.confirm('恢复「' + item?.prior?.label + '」？原有效期不变，已发出的回复不会改变。')
    )
      return
    setBusy(true)
    fail('')
    announce('')
    try {
      await api('preferences', {
        customerId: customer.id,
        id: item?.id,
        revision: item?.revision,
        linkRevision: item?.linkRevision,
        sourceId:
          action === 'undo_replace'
            ? item?.prior?.messageId
            : (source?.id ?? (action === 'unlink_source' ? item?.linkId : undefined)),
        sourceRevision: action === 'undo_replace' ? item?.prior?.revision : source?.revision,
        confirm: ['link_source', 'unlink_source', 'undo_replace', 'replace', 'override'].includes(action),
        days,
        action,
        label: action === 'create' ? label : undefined,
      })
      const notices: Record<string, string> = {
        link_source: '已关联原话，偏好范围未变',
        unlink_source: '已解除关联',
        ignore: item?.prior ? '已保留原偏好' : '已忽略该提议',
        once: '仅用于这次询价',
        forget: '已忘记这条偏好',
        undo_replace: '已恢复原偏好',
        override: '已在该范围采用，其他会话不变',
        replace: '已替换偏好，可在替换记录中撤销',
      }
      announce(notices[action] || '已记住偏好')
      setDurations({})
      choose('')
      setLinking('')
      onChange?.()
      await reload()
    } catch (e) {
      fail((e as Error).message)
    } finally {
      setBusy(false)
      refresh((x) => x + 1)
    }
  }
  const all = [...(data?.items || [])]
  if (pinned) all.sort((a, b) => Number(b.origin?.id === pinned) - Number(a.origin?.id === pinned))
  const items = compact && !expanded ? all.slice(0, 2) : all
  return (
    <div className={'qf-prefs' + (compact ? ' is-compact' : '')} aria-label="客户偏好">
      {error && (
        <div role="alert">
          {error}{' '}
          <button
            onClick={() => {
              fail('')
              refresh((x) => x + 1)
            }}
          >
            刷新
          </button>
        </div>
      )}
      {!data && !error && <small>正在读取偏好…</small>}
      {data && !all.length && <small>还没有记住的偏好</small>}
      {items.map((p) => (
        <div key={p.id} className="qf-pref">
          <div>
            <strong>{p.label}</strong>
            <span>{p.status === 'pending' ? '待确认' : p.status === 'temporary' ? '仅这次' : '已确认'}</span>
          </div>
          {p.scope && (
            <small>
              {p.scope}
              {p.expiresOn && ' · 有效至 ' + p.expiresOn}
            </small>
          )}
          {p.conflict && p.prior ? (
            <div className="pref-compare" role="group" aria-label="偏好对照">
              <div>
                <Evidence item={p.prior} title="原偏好" original pinned={pinned} />
                <Evidence item={p} title="这次提出" pinned={pinned} />
              </div>
              <small>
                {p.prior.messageId
                  ? '核对前，此范围暂停沿用旧偏好。'
                  : '客户通用偏好会保留，仅覆盖上方范围。'}
                本次回复优先按客户原话拟稿。
              </small>
            </div>
          ) : (
            <>
              <div className="pref-origin">
                <small>
                  {!p.messageId ? '手动添加' : p.status === 'pending' ? '来自客户消息' : '从消息采纳'}
                  {p.origin && (
                    <>
                      {' '}
                      · {channelName[p.origin.channel]} · {stamp(p.origin.at)}
                    </>
                  )}
                  {(p.messageId || p.linkId) && !p.origin && ' · 原消息不可用'}
                  {!p.messageId && !p.linkId && !compact && ' · 未关联来信'}
                </small>
                {p.origin && p.origin.id === pinned && <small>来自当前原话</small>}
                {p.origin && p.origin.id !== pinned && (
                  <a href={originHref(p.origin)}>
                    {p.origin.room ? '定位原话' : '查看来源消息'}
                    <ArrowUpRight aria-hidden size={14} />
                  </a>
                )}
              </div>
              {(!!p.source || p.updatedBy) && (
                <details>
                  <summary>{p.source ? '查看原话' : '添加记录'}</summary>
                  {p.source && <p>{p.source}</p>}
                  {p.updatedBy && (
                    <small>
                      {p.updatedBy} {p.messageId ? '确认' : '添加'} · {stamp(p.updatedAt)}
                    </small>
                  )}
                  {p.linkId && (
                    <small>
                      由 {p.linkedBy} 补关联 · {stamp(p.linkedAt)}
                    </small>
                  )}
                </details>
              )}
            </>
          )}
          {p.status === 'confirmed' && p.prior && (
            <details className="pref-replaced">
              <summary>替换记录</summary>
              <Evidence item={p.prior} title="替换前" original pinned={pinned} />
              {!readOnly && data?.canEdit && (
                <button disabled={busy} onClick={() => change('undo_replace', p)}>
                  撤销替换
                </button>
              )}
            </details>
          )}
          {!readOnly && data?.canEdit && (
            <div className="pref-actions">
              {p.status === 'pending' ? (
                <>
                  {duration(p.id)}
                  <button
                    disabled={busy}
                    onClick={() =>
                      change(p.conflict ? (p.prior?.messageId ? 'replace' : 'override') : 'confirm', p)
                    }
                  >
                    {p.conflict ? (p.prior?.messageId ? '替换原偏好' : '仅此范围采用') : '记住偏好'}
                  </button>
                  {p.canOnce !== false && (
                    <button disabled={busy} onClick={() => change('once', p)}>
                      仅这次
                    </button>
                  )}
                  <button disabled={busy} onClick={() => change('ignore', p)}>
                    {p.conflict ? '保留原偏好' : '忽略'}
                  </button>
                </>
              ) : (
                <>
                  {!p.messageId &&
                    !compact &&
                    (p.linkId ? (
                      <button disabled={busy} onClick={() => change('unlink_source', p)}>
                        解除关联
                      </button>
                    ) : (
                      <button
                        disabled={busy}
                        aria-expanded={linking === p.id}
                        onClick={() => setLinking(linking === p.id ? '' : p.id)}
                      >
                        关联原话
                      </button>
                    ))}
                  <button disabled={busy} onClick={() => change('forget', p)}>
                    忘记
                  </button>
                </>
              )}
            </div>
          )}
          {!readOnly && data?.canEdit && !compact && linking === p.id && !p.linkId && !p.messageId && (
            <SourcePicker
              messages={(messages || []).filter(
                (m) => m.customerId === customer.id && m.status !== 'archived' && m.text.trim()
              )}
              busy={busy}
              cancel={() => setLinking('')}
              confirm={(m) => change('link_source', p, m)}
            />
          )}
        </div>
      ))}
      {compact && all.length > 2 && (
        <button onClick={() => expand(!expanded)}>
          {expanded ? '收起' : '查看全部 ' + all.length + ' 条'}
        </button>
      )}
      {!compact && !readOnly && data?.canEdit && (
        <div className="pref-create">
          <select
            className="field"
            aria-label="选择客户偏好"
            value={label}
            onChange={(e) => choose(e.target.value)}
          >
            <option value="">选择偏好 · 该客户全部会话</option>
            {data.choices?.map((x) => (
              <option key={x}>{x}</option>
            ))}
          </select>
          {label && duration('manual')}
          <button disabled={busy || !label} onClick={() => change('create')}>
            确认添加
          </button>
        </div>
      )}
      {notice && <small role="status">{notice}</small>}
    </div>
  )
}

const channelName: Record<InboxMessage['channel'], string> = {
  web: '网页会话',
  wechat_lab: '微信模拟',
  wechat: '微信',
  wecom: '企业微信',
  phone: '电话',
  email: '邮件',
  other: '其他',
}
const stamp = (at?: string) => at?.slice(0, 16).replace('T', ' ')
const originHref = (origin: NonNullable<Preference['origin']>) =>
  origin.room ? '#chats/' + origin.room + '/' + origin.id + '/memory' : '#inbox/' + origin.id

function Evidence({
  item,
  title,
  original,
  pinned,
}: {
  item: Preference
  title: string
  original?: boolean
  pinned?: string
}) {
  return (
    <section className="pref-evidence">
      <small>
        {title} · {item.scope}
      </small>
      <strong>{item.label}</strong>
      {item.source && <p>{item.source}</p>}
      {item.origin ? (
        <div>
          <small>{stamp(item.origin.at)}</small>
          {item.origin.id === pinned ? (
            <small>来自当前原话</small>
          ) : (
            <a href={originHref(item.origin)}>
              {original ? '查看旧原话' : '查看新原话'}
              <ArrowUpRight size={14} aria-hidden />
            </a>
          )}
        </div>
      ) : (
        <small>{item.messageId || item.linkId ? '原消息不可用' : '手动添加'}</small>
      )}
      {original && item.updatedBy && (
        <small>
          {item.updatedBy} · {stamp(item.updatedAt)} {item.expiresOn ? ' · 有效至 ' + item.expiresOn : ''}
        </small>
      )}
    </section>
  )
}

function SourcePicker({
  messages,
  busy,
  cancel,
  confirm,
}: {
  messages: InboxMessage[]
  busy: boolean
  cancel: () => void
  confirm: (m: InboxMessage) => void
}) {
  const [query, search] = useState('')
  const [selected, choose] = useState<InboxMessage>()
  const [limit, more] = useState(8)
  const matches = messages.filter((m) =>
    [m.text, m.sender, m.subject, stamp(m.createdAt), channelName[m.channel]].some((v) =>
      v?.toLowerCase().includes(query.trim().toLowerCase())
    )
  )
  const current = selected && matches.find((m) => m.id === selected.id && m.revision === selected.revision)
  return (
    <div className="pref-picker">
      <label>
        <Search size={15} />
        <input
          autoFocus
          value={query}
          aria-label="搜索客户来信"
          placeholder="搜索原话、日期或渠道"
          onChange={(e) => {
            search(e.target.value)
            choose(undefined)
            more(8)
          }}
        />
      </label>
      {!matches.length && (
        <small>
          {messages.length ? '没有匹配的来信' : '这位客户还没有可关联的来信。手动添加的偏好可以单独使用。'}
        </small>
      )}
      <div className="pref-options">
        {matches.slice(0, limit).map((m) => (
          <button key={m.id} aria-pressed={current?.id === m.id} disabled={busy} onClick={() => choose(m)}>
            <small>
              {channelName[m.channel]} · {stamp(m.createdAt)} {m.sender && ' · ' + m.sender}
            </small>
            <span>{m.text}</span>
            {current?.id === m.id && <Check size={16} />}
          </button>
        ))}
        {matches.length > limit && <button onClick={() => more(limit + 12)}>继续加载</button>}
      </div>
      <div className="pref-actions">
        <small>仅补充出处，不改变偏好的适用范围。</small>
        <button disabled={busy} onClick={cancel}>
          取消
        </button>
        <button disabled={busy || !current} onClick={() => current && confirm(current)}>
          确认关联
        </button>
      </div>
    </div>
  )
}
