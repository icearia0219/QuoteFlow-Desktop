const button = document.getElementById('retry')
const hint = document.querySelector('[role=status]')
button.onclick = async () => {
  button.disabled = true
  hint.textContent = '正在重新连接…'
  try {
    const r = await window.quoteFlowDesktop.retry()
    if (!r.ok) hint.textContent = r.error.message
  } catch {
    hint.textContent = '连接中断，请重新启动桌面应用。'
  } finally {
    button.disabled = false
  }
}
document.getElementById('logs').onclick = async () => {
  const r = await window.quoteFlowDesktop.openLogs()
  if (!r.ok) hint.textContent = r.error.message
}
