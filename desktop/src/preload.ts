import { contextBridge, ipcRenderer } from 'electron'
import type { DesktopBridge, HostStatus } from '../../web/src/desktop-bridge.js' with {
  'resolution-mode': 'import',
}

const bridge: DesktopBridge = {
  status: () => ipcRenderer.invoke('desktop:status'),
  back: () => ipcRenderer.invoke('desktop:back'),
  forward: () => ipcRenderer.invoke('desktop:forward'),
  openLogs: () => ipcRenderer.invoke('desktop:logs'),
  retry: () => ipcRenderer.invoke('desktop:retry'),
  subscribe(listener) {
    const receive = (_e: unknown, status: HostStatus) => listener(status)
    ipcRenderer.on('desktop:changed', receive)
    return () => ipcRenderer.removeListener('desktop:changed', receive)
  },
}
contextBridge.exposeInMainWorld('quoteFlowDesktop', bridge)
