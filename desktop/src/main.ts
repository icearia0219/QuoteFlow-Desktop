import { app, BrowserWindow, ipcMain, Menu, session, shell, type WebContents } from 'electron'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { RuntimeHost } from './host'
import { inRuntime, isPage } from './policy'
import type { HostStatus, Reply } from '../../web/src/desktop-bridge.js' with { 'resolution-mode': 'import' }

const smoke = app.commandLine.hasSwitch('qf-smoke')
const override = app.commandLine.getSwitchValue('user-data-dir')
if (override) app.setPath('userData', resolve(override))
else app.setPath('userData', join(app.getPath('appData'), 'QuoteFlow'))
app.setAppUserModelId('com.quoteflow.desktop')
const version = app.getVersion()
const failedPage = pathToFileURL(join(__dirname, '../assets/recovery.html')).href
const runtimeDir = app.isPackaged ? join(process.resourcesPath, 'runtime') : join(__dirname, '../runtime')
let main: BrowserWindow | undefined
let preview: BrowserWindow | undefined
let phase: HostStatus['runtime'] = 'starting'
let stopping = false,
  allowQuit = false
let trustedOrigin = ''
const host = new RuntimeHost(runtimeDir, app.getPath('userData'), version, () => {
  if (stopping) return
  phase = 'offline'
  preview?.close()
  broadcast()
})

function trusted(wc: WebContents) {
  return (
    !wc.isDestroyed() &&
    (wc === main?.webContents || wc === preview?.webContents) &&
    (isPage(wc.getURL(), trustedOrigin) || wc.getURL() === failedPage)
  )
}
function status(wc: WebContents): HostStatus {
  const history = wc.navigationHistory
  return {
    version,
    runtime: phase,
    logAvailable: host.logAvailable,
    canBack: history.canGoBack(),
    canForward: history.canGoForward(),
  }
}
function broadcast() {
  for (const w of [main, preview]) {
    if (w && !w.isDestroyed() && trusted(w.webContents))
      w.webContents.send('desktop:changed', status(w.webContents))
  }
}
function registerIPC() {
  const failure = (code: string, message: string) => ({ ok: false as const, error: { code, message } })
  function command<T>(name: string, run: (wc: WebContents) => Promise<T> | T) {
    ipcMain.handle('desktop:' + name, async (e, ...args: unknown[]): Promise<Reply<T>> => {
      if (args.length || !trusted(e.sender) || e.senderFrame !== e.sender.mainFrame)
        return failure('denied', '窗口来源无效，请重新启动桌面端。')
      try {
        return { ok: true, data: await run(e.sender) }
      } catch {
        return failure('unavailable', '操作未完成，请检查桌面日志或重试。')
      }
    })
  }
  command('status', (wc) => status(wc))
  command('back', (wc) => {
    if (wc.navigationHistory.canGoBack()) wc.navigationHistory.goBack()
  })
  command('forward', (wc) => {
    if (wc.navigationHistory.canGoForward()) wc.navigationHistory.goForward()
  })
  command('logs', async () => {
    if (await shell.openPath(host.logs)) throw Error('logs')
  })
  command('retry', async (wc) => {
    if (wc !== main?.webContents || phase !== 'offline' || stopping) throw Error('state')
    await boot()
  })
}
function configureNetwork() {
  const ses = session.fromPartition('quoteflow-window')
  // Allow copying customer replies without granting clipboard read access.
  const canWrite = (wc: WebContents | null, permission: string) =>
    permission === 'clipboard-sanitized-write' && !!wc && trusted(wc) && isPage(wc.getURL(), host.origin)
  ses.setPermissionRequestHandler((wc, permission, respond) => respond(canWrite(wc, permission)))
  ses.setPermissionCheckHandler((wc, permission) => canWrite(wc, permission))
  // Main alone adds the ephemeral capability. Never add it to arbitrary origins.
  ses.webRequest.onBeforeRequest((details, cb) => {
    const url = details.url
    const localRecovery = url === failedPage || url === new URL('recovery.js', failedPage).href
    const blob = url.startsWith('blob:') && inRuntime(url.slice(5), host.origin)
    cb({ cancel: !(localRecovery || blob || inRuntime(url, host.origin)) })
  })
  ses.webRequest.onBeforeSendHeaders((details, cb) => {
    if (!inRuntime(details.url, host.origin)) return cb({ requestHeaders: details.requestHeaders })
    cb({ requestHeaders: { ...details.requestHeaders, 'X-QuoteFlow-Desktop': host.credential() } })
  })
  ses.webRequest.onHeadersReceived((details, cb) => {
    if (!inRuntime(details.url, host.origin)) return cb({})
    cb({
      responseHeaders: {
        ...details.responseHeaders,
        'Content-Security-Policy': [
          "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self'; frame-src 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'none'; base-uri 'none'",
        ],
      },
    })
  })
  ses.on('will-download', (event, item) => {
    if (
      !item.getURL().startsWith('blob:' + host.origin + '/') ||
      !/\.(?:xlsx|json|eml)$/i.test(item.getFilename())
    )
      event.preventDefault()
  })
}
function createWindow(isPreview = false) {
  const win = new BrowserWindow({
    title: 'QuoteFlow',
    width: isPreview ? 1080 : 1440,
    height: isPreview ? 820 : 940,
    minWidth: 840,
    minHeight: 610,
    parent: isPreview ? main : undefined,
    show: false,
    autoHideMenuBar: true,
    backgroundColor: '#ffffff',
    titleBarStyle: 'hidden',
    titleBarOverlay: { color: '#fafafa', symbolColor: '#363638', height: 38 },
    icon: join(__dirname, '../assets/quoteflow.ico'),
    webPreferences: {
      preload: join(__dirname, 'preload.js'),
      nodeIntegration: false,
      contextIsolation: true,
      sandbox: true,
      partition: 'quoteflow-window',
      webSecurity: true,
      webviewTag: false,
      devTools: !app.isPackaged || smoke,
      backgroundThrottling: !smoke,
      offscreen: smoke,
    },
  })
  const wc = win.webContents
  wc.on('will-navigate', (e, url) => {
    if (!isPage(url, host.origin)) e.preventDefault()
  })
  wc.on('will-redirect', (e) => e.preventDefault())
  wc.setWindowOpenHandler(({ url }) => {
    if (isPage(url, host.origin) && /^#logs\/[0-9a-f]{32}$/.test(new URL(url).hash)) {
      if (!preview || preview.isDestroyed()) preview = createWindow(true)
      void preview.loadURL(url).catch(() => host.log('desktop event=preview_failed'))
      if (!smoke) preview.focus()
    }
    return { action: 'deny' }
  })
  wc.on('did-navigate-in-page', broadcast)
  wc.on('did-finish-load', () => {
    wc.navigationHistory.clear()
    broadcast()
    if (!smoke && !win.isVisible()) win.show()
  })
  wc.on('render-process-gone', () => {
    if (!stopping && !isPreview) void offline()
  })
  wc.on('did-fail-load', (_e, code, _desc, failedURL, isMain) => {
    if (isMain && code !== -3 && !isPreview && !stopping && failedURL !== failedPage && phase !== 'starting')
      void offline()
  })
  win.on('closed', () => {
    if (isPreview) {
      preview = undefined
      return
    }
    main = undefined
    if (!stopping) app.quit()
  })
  return win
}
async function offline() {
  if (!main || main.isDestroyed() || stopping) return
  phase = 'offline'
  preview?.close()
  host.log('desktop event=unavailable')
  await main.loadURL(failedPage).catch(() => host.log('desktop event=recovery_failed'))
  broadcast()
}
async function boot() {
  phase = 'starting'
  broadcast()
  try {
    await host.start()
    if (!main || stopping) return
    trustedOrigin = host.origin
    await main.loadURL(host.origin + '/#home')
    if (!host.origin) throw Error('stopped')
    phase = 'ready'
    broadcast()
  } catch {
    await offline()
  }
}

if (!app.requestSingleInstanceLock()) {
  app.quit()
} else {
  app.on('second-instance', () => {
    if (main && !smoke) {
      if (main.isMinimized()) main.restore()
      main.show()
      main.focus()
    }
  })
  app.on('before-quit', (e) => {
    if (allowQuit) return
    e.preventDefault()
    if (stopping) return
    stopping = true
    void host.stop().finally(() => {
      allowQuit = true
      app.quit()
    })
  })
  app.on('window-all-closed', () => app.quit())
  void app
    .whenReady()
    .then(() => {
      Menu.setApplicationMenu(null)
      configureNetwork()
      registerIPC()
      main = createWindow()
      return boot()
    })
    .catch(() => {
      host.log('desktop event=init_failed')
      app.quit()
    })
}
