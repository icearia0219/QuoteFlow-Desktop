import { useEffect, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { ArrowRight, Check, Copy, LogOut, RefreshCw, UserPlus } from 'lucide-react'
import { api, Avatar, bindViewer, Modal, roleLabels, QuoteLabels, workspaceLabels } from './shared'
import type { Member } from './types'
import { newCredentialsError, passwordHint, usernameHint } from './credentials'

type Session = { user: Member | null; demoAvailable: boolean; first: boolean }
type Invite = { invite: string; expiresAt: string }
const workspaceChoices = [
  ['team', '创建团队'],
  ['join', '使用邀请码'],
] as const
type WorkspaceChoice = 'personal' | (typeof workspaceChoices)[number][0]
const notice = typeof BroadcastChannel !== 'undefined' ? new BroadcastChannel('quoteflow-auth') : null

// Clear the entire React tree, including unsaved customer text and the last
// handoff result, when the browser changes to a different account.
function restart() {
  history.replaceState(null, '', location.pathname + '#home')
  location.reload()
}

export function SessionGate({ children }: { children: (user: Member) => ReactNode }) {
  const [session, setSession] = useState<Session>()
  const [error, setError] = useState('')
  function accept(next: Session) {
    bindViewer(next.user?.id || '')
    setSession(next)
  }
  useEffect(() => {
    api<Session>('auth')
      .then(accept)
      .catch((e) => setError(e.message))
    window.addEventListener('quoteflow:session-ended', restart)
    notice?.addEventListener('message', restart)
    const restored = (e: PageTransitionEvent) => {
      if (e.persisted) restart()
    }
    window.addEventListener('pageshow', restored)
    return () => {
      window.removeEventListener('quoteflow:session-ended', restart)
      notice?.removeEventListener('message', restart)
      window.removeEventListener('pageshow', restored)
    }
  }, [])
  if (!session)
    return (
      <div className="empty">
        {error || '正在检查登录状态…'}
        {error && (
          <button className="link" onClick={restart}>
            重试
          </button>
        )}
      </div>
    )
  if (session.user)
    return (
      <QuoteLabels.Provider value={workspaceLabels(session.user)}>
        {children(session.user)}
      </QuoteLabels.Provider>
    )
  return (
    <SignIn
      session={session}
      enter={(next) => {
        notice?.postMessage('changed')
        accept(next)
      }}
    />
  )
}

function SignIn({ session, enter }: { session: Session; enter: (next: Session) => void }) {
  const [register, setRegister] = useState(false)
  const [choice, setChoice] = useState<WorkspaceChoice>('personal')
  const join = choice === 'join'
  const personal = choice === 'personal'
  const [error, setError] = useState('')
  const [loading, setLoading] = useState('')
  const busy = !!loading
  function switchMode() {
    setChoice('personal')
    setError('')
    setRegister(!register)
  }
  async function submit(
    mode: 'login' | 'register' | 'demo',
    data: Record<string, FormDataEntryValue | boolean>
  ) {
    if (busy) return
    setLoading(mode)
    setError('')
    try {
      const next = await api<Session>('auth/' + mode, data)
      if (!next.user) throw new Error('登录未完成，请重试。')
      enter(next)
    } catch (e) {
      setError((e as Error).message)
      setLoading('')
    }
  }
  function onSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const values = Object.fromEntries(new FormData(e.currentTarget))
    for (const key of ['username', 'name', 'invite', 'teamName']) {
      if (typeof values[key] === 'string') values[key] = values[key].trim()
    }
    if (register) {
      const problem = newCredentialsError(String(values.username), String(values.password))
      if (problem) {
        setError(problem)
        return
      }
    }
    if (register && join && !values.invite) {
      setError('请输入管理员提供的邀请码。')
      return
    }
    submit(register ? 'register' : 'login', register && personal ? { ...values, personal: true } : values)
  }
  return (
    <main className="qf-auth">
      <section aria-labelledby="auth-title">
        <div className="qf-wordmark">
          <img src="/logo.svg" alt="" width={34} height={34} />
          QuoteFlow
        </div>
        <h1 id="auth-title">
          {register ? (personal ? '注册个人账号' : join ? '加入团队' : '创建团队') : '登录工作区'}
        </h1>
        {register && (
          <>
            {!personal && (
              <div className="qf-workspace-choice" role="group" aria-label="团队注册方式">
                {workspaceChoices.map(([kind, title]) => (
                  <button
                    key={kind}
                    type="button"
                    aria-pressed={kind === choice}
                    disabled={busy}
                    onClick={() => {
                      setChoice(kind)
                      setError('')
                    }}
                  >
                    {title}
                  </button>
                ))}
              </div>
            )}
            <p role="status">
              {personal
                ? '客户资料和报价独立保存，确认报价后即可导出。'
                : join
                  ? '输入管理员提供的一次性邀请码，与团队共享客户和报价。'
                  : session.first && !session.demoAvailable
                    ? '管理员将接管本机原有业务数据。报价需另一位成员审核。'
                    : '你将成为管理员，可邀请销售和审核员。报价需由另一位有权限的成员审核。'}
            </p>
          </>
        )}
        <form key={register ? 'register' : 'login'} onSubmit={onSubmit}>
          {register && (
            <label>
              姓名
              <input
                required
                className="field"
                name="name"
                maxLength={32}
                placeholder={personal ? '报价记录中显示的姓名' : '团队中显示的姓名'}
                autoComplete="name"
              />
            </label>
          )}
          <label>
            用户名
            <input
              required
              className="field"
              name="username"
              autoComplete="username"
              autoCapitalize="none"
              spellCheck={false}
              placeholder={register ? usernameHint : '输入用户名'}
            />
          </label>
          <label>
            密码
            <input
              required
              className="field"
              name="password"
              type="password"
              autoComplete={register ? 'new-password' : 'current-password'}
              placeholder={register ? passwordHint : '输入密码'}
            />
          </label>
          {register && !personal && (
            <div>
              {join ? (
                <label key="invite">
                  邀请码
                  <input
                    className="field"
                    name="invite"
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    required
                    placeholder="粘贴团队邀请码"
                  />
                </label>
              ) : (
                <label key="teamName">
                  工作区名称
                  <input
                    name="teamName"
                    className="field"
                    placeholder="选填，默认使用姓名"
                    maxLength={60}
                    autoComplete="organization"
                  />
                </label>
              )}
            </div>
          )}
          {error && (
            <div className="warning" role="alert">
              {error}
            </div>
          )}
          <button type="submit" className="btn primary" disabled={busy}>
            {loading === 'register'
              ? '正在创建…'
              : loading === 'login'
                ? '正在登录…'
                : register
                  ? '创建账号'
                  : '登录'}
            <ArrowRight size={16} />
          </button>
        </form>
        <div className="switch-signin">
          {register ? '已有账号？' : '还没有账号？'}{' '}
          <button className="link" disabled={busy} onClick={switchMode}>
            {register ? '返回登录' : '注册账号'}
          </button>
          {register && (
            <>
              <span aria-hidden="true"> · </span>
              <button
                className="link"
                disabled={busy}
                onClick={() => {
                  setChoice(personal ? 'team' : 'personal')
                  setError('')
                }}
              >
                {personal ? '团队注册' : '返回个人注册'}
              </button>
            </>
          )}
        </div>
        {!register && session.demoAvailable && (
          <div className="demo-access">
            <button className="btn" onClick={() => submit('demo', {})} disabled={busy}>
              {loading === 'demo' ? '正在打开…' : '进入演示工作区'}
            </button>
            <small>演示数据在本机共享，请勿录入真实客户信息。</small>
          </div>
        )}
      </section>
    </main>
  )
}

function InviteMember({ close }: { close: () => void }) {
  const [role, setRole] = useState('reviewer')
  const [code, setCode] = useState<Invite>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [copied, setCopied] = useState(false)
  async function create() {
    setBusy(true)
    setError('')
    try {
      setCode(await api<Invite>('auth/invite', { role }))
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  async function copy() {
    if (!code) return
    try {
      await navigator.clipboard.writeText(code.invite)
      setError('')
      setCopied(true)
    } catch {
      setError('请选中邀请码手动复制。')
    }
  }
  return (
    <Modal
      title="邀请成员"
      close={() => {
        if (!busy) close()
      }}
    >
      {!code ? (
        <>
          <label>
            成员角色
            <select className="field" value={role} onChange={(e) => setRole(e.target.value)} disabled={busy}>
              <option value="reviewer">审核员</option>
              <option value="sales">销售</option>
            </select>
          </label>
          <p>
            新成员可以查看和编辑团队的商品、客户和报价。
            {role === 'reviewer'
              ? '审核员还可以审核其他人编制并提交的报价。'
              : '销售只能提交报价，不能审核。'}
          </p>
          <div className="end">
            <button className="btn primary" disabled={busy} onClick={create}>
              {busy ? '正在生成…' : '生成邀请码'}
            </button>
          </div>
        </>
      ) : (
        <>
          <p>
            请将此码单独交给受邀{role === 'reviewer' ? '审核员' : '销售'}
            。对方在本机登录页依次选择「注册账号」「团队注册」「使用邀请码」即可加入。
          </p>
          <label>
            邀请码
            <input
              className="field qf-code"
              readOnly
              value={code.invite}
              onFocus={(e) => e.target.select()}
            />
          </label>
          <p>仅可使用一次，{new Date(code.expiresAt).toLocaleString('zh-CN', { hour12: false })} 到期。</p>
          <div className="end">
            <button className="btn" onClick={close}>
              完成
            </button>
            <button className="btn primary" onClick={copy}>
              {copied ? <Check /> : <Copy />}
              {copied ? '已复制' : '复制邀请码'}
            </button>
          </div>
        </>
      )}
      {error && (
        <div role="alert" className="warning">
          {error}
        </div>
      )}
    </Modal>
  )
}

export function TeamSettings({ user }: { user: Member }) {
  const [members, setMembers] = useState<Member[]>([])
  const [inviting, setInviting] = useState(false)
  const [error, setError] = useState('')
  const [leaving, setLeaving] = useState(false)
  const [loading, setLoading] = useState(false)
  const demo = user.role === 'demo'
  async function refresh() {
    if (demo || user.personal) return
    setLoading(true)
    setError('')
    try {
      const { members } = await api<{ members: Member[] }>('auth/members')
      setMembers(members)
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setLoading(false)
    }
  }
  useEffect(() => {
    refresh()
    const focus = () => {
      if (document.visibilityState === 'visible') refresh()
    }
    document.addEventListener('visibilitychange', focus)
    return () => document.removeEventListener('visibilitychange', focus)
  }, [user.id, user.personal])
  async function logout() {
    setLeaving(true)
    try {
      await api('auth/logout', {})
      notice?.postMessage('changed')
      restart()
    } catch (e) {
      setError((e as Error).message)
      setLeaving(false)
    }
  }
  return (
    <section className="panel pad settings qf-team">
      <div className="qf-user-row">
        <Avatar name={user.name} />
        <div className="grow mincol">
          <h2>
            {user.name}
            {!demo && <small>@{user.username}</small>}
          </h2>
          <span>
            {user.personal ? (
              '个人工作区'
            ) : (
              <>
                {user.teamName} · {demo ? '演示工作区' : roleLabels[user.role]}
              </>
            )}
          </span>
        </div>
        <button className="btn" onClick={logout} disabled={leaving}>
          <LogOut />
          {leaving ? '正在退出…' : '退出登录'}
        </button>
      </div>
      {demo ? (
        <p>演示数据在本机共享。正式使用请退出登录，注册个人账号即可独立报价。多人协作可选择「团队注册」。</p>
      ) : user.personal ? (
        <p>客户、商品和报价仅供当前账号使用。确认草稿后即可导出正式报价，系统不会自动发送给客户。</p>
      ) : (
        <>
          <div className="qf-members-title">
            <h3>团队成员</h3>
            <button className="icon" aria-label="刷新成员列表" onClick={refresh} disabled={loading}>
              <RefreshCw size={15} />
            </button>
            {user.role === 'admin' && (
              <button className="btn" onClick={() => setInviting(true)}>
                <UserPlus />
                邀请成员
              </button>
            )}
          </div>
          <div className="qf-roster">
            {members.map((member) => (
              <div key={member.id}>
                <b>
                  {member.name}
                  {member.id === user.id ? '（我）' : ''}
                </b>
                <small>@{member.username}</small>
                <span>{roleLabels[member.role]}</span>
              </div>
            ))}
          </div>
          <p>
            团队成员共享客户、商品和报价。每份报价需由另一位管理员或审核员审核，制单人和提交人都不能审核该版本。
          </p>
          {inviting && (
            <InviteMember
              close={() => {
                setInviting(false)
                refresh()
              }}
            />
          )}
        </>
      )}
      {error && (
        <div className="warning" role="alert">
          {error}
        </div>
      )}
    </section>
  )
}
