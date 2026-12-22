// Contract shared with the web client. No Electron or Node types cross this boundary.
export type HostStatus = {
  version: string
  runtime: 'ready' | 'starting' | 'offline'
  canBack: boolean
  canForward: boolean
  logAvailable: boolean
}
export type Reply<T> = { ok: true; data: T } | { ok: false; error: { code: string; message: string } }
export interface DesktopBridge {
  status(): Promise<Reply<HostStatus>>
  back(): Promise<Reply<void>>
  forward(): Promise<Reply<void>>
  openLogs(): Promise<Reply<void>>
  retry(): Promise<Reply<void>>
  subscribe(listener: (status: HostStatus) => void): () => void
}
