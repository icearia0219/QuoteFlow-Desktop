import { useEffect, useState } from 'react'
import { ArrowLeft, ArrowRight, ChevronDown, FolderOpen, Monitor, RefreshCw } from 'lucide-react'
import type { DesktopBridge, HostStatus } from './desktop-bridge'
import { Modal } from './shared'
import './desktop.css'

declare global {
  interface Window {
    quoteFlowDesktop?: DesktopBridge
  }
}
const desktop = window.quoteFlowDesktop
if (desktop) document.documentElement.classList.add('desktop-shell')

export function DesktopBar() {
  const [state, update] = useState<HostStatus>()
  const [show, open] = useState(false)
  const [notice, inform] = useState('')
  useEffect(() => {
    if (!desktop) return
    let active = true
    const off = desktop.subscribe((s) => {
      update(s)
      if (s.runtime === 'offline') open(true)
    })
    desktop
      .status()
      .then((r) => {
        if (!active) return
        if (r.ok) {
          update(r.data)
          if (r.data.runtime === 'offline') open(true)
        } else inform(r.error.message)
      })
      .catch(() => {
        if (active) inform('无法连接桌面端，请重新启动。')
      })
    return () => {
      active = false
      off()
    }
  }, [])
  if (!desktop) return null
  const label =
    state?.runtime === 'offline' ? '服务已中断' : state?.runtime === 'ready' ? '本地运行' : '正在连接'
  async function run(action: 'back' | 'forward' | 'openLogs' | 'retry') {
    if (!desktop) return
    inform('')
    try {
      const response = await desktop[action]()
      if (!response.ok) {
        inform(response.error.message)
        open(true)
      }
    } catch {
      inform('桌面操作未完成，请重新启动后再试。')
    }
  }
  return (
    <>
      <div className="desktop-bar">
        <img src="/logo.svg" alt="" width={20} height={20} />
        <strong>QuoteFlow</strong>
        <div className="desk-nav">
          <button onClick={() => run('back')} disabled={!state?.canBack} aria-label="后退">
            <ArrowLeft size={16} />
          </button>
          <button onClick={() => run('forward')} disabled={!state?.canForward} aria-label="前进">
            <ArrowRight size={16} />
          </button>
        </div>
        <button
          className="desk-host"
          onClick={() => open(true)}
          aria-label="桌面端信息"
          aria-haspopup="dialog"
        >
          <Monitor size={14} />
          {label}
          <ChevronDown size={13} />
        </button>
      </div>
      {show && (
        <Modal title="桌面端信息" close={() => open(false)}>
          <section className="desktop-about">
            <div>
              <img src="/logo.svg" width={38} alt="" />
              <div>
                <b>QuoteFlow {state?.version}</b>
                <small>Windows 桌面版　·　{label}</small>
              </div>
            </div>
            <p>
              客户、报价和订单保存在当前 Windows
              用户的桌面工作区，与网页版数据分开。已启用的模型连接仅在本次登录期间有效。
            </p>
            {state && !state.logAvailable && (
              <p className="warning">桌面日志暂时不可写，请检查用户目录。业务记录可在运行记录中查看。</p>
            )}
            {state?.runtime === 'offline' && (
              <div className="warning" role="alert">
                本地服务意外退出。重连会重新加载页面，请先复制未保存的输入。重新登录后可恢复已完成的询价。
              </div>
            )}
            {notice && <p role="alert">{notice}</p>}
            <div className="actions">
              <button className="btn" onClick={() => run('openLogs')}>
                <FolderOpen />
                打开日志目录
              </button>
              {state?.runtime === 'offline' && (
                <button className="btn primary" onClick={() => run('retry')}>
                  <RefreshCw />
                  重新连接
                </button>
              )}
            </div>
          </section>
        </Modal>
      )}
    </>
  )
}
