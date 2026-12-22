import { spawn, type ChildProcessWithoutNullStreams } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { appendFileSync, mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { createInterface } from 'node:readline'
import { cleanChildEnv, readyOrigin, runtimeEvent } from './policy'

// Collect only the explicitly supported channel settings before Electron creates a renderer.
const channelEnv: NodeJS.ProcessEnv = {}
for (const name of [
  'CHANNEL_TEAM',
  'MAIL_ADDRESS',
  'MAIL_USERNAME',
  'MAIL_PASSWORD',
  'MAIL_IMAP',
  'MAIL_SMTP',
  'WECOM_CORP_ID',
  'WECOM_SECRET',
  'WECOM_OPEN_KFID',
]) {
  const key = 'QUOTEFLOW_' + name
  if (process.env[key]) channelEnv[key] = process.env[key]
  delete process.env[key]
}
export class RuntimeHost {
  private proc?: ChildProcessWithoutNullStreams
  private bearer = ''
  origin = ''
  private active = false
  private stopping?: Promise<void>
  readonly logs: string
  logAvailable = true
  constructor(
    private readonly base: string,
    private readonly profile: string,
    private readonly version: string,
    private readonly offline: () => void,
  ) {
    this.logs = join(profile, 'logs')
    try {
      mkdirSync(this.logs, { recursive: true })
    } catch {
      this.logAvailable = false
    }
  }
  log(event: string) {
    try {
      appendFileSync(join(this.logs, 'desktop.log'), new Date().toISOString() + ' ' + event + '\n', {
        mode: 0o600,
      })
    } catch {
      this.logAvailable = false
    }
  }
  credential() {
    return this.bearer
  }
  async start() {
    await this.stop()
    this.log('desktop event=starting version=' + this.version)
    const token = randomBytes(32).toString('hex')
    const proc = spawn(join(this.base, 'quoteflow-runtime.exe'), [], {
      cwd: this.base,
      windowsHide: true,
      env: {
        ...cleanChildEnv(process.env, token, join(this.profile, 'workspace', 'workspace.json')),
        ...channelEnv,
      },
      stdio: ['pipe', 'pipe', 'pipe'],
    })
    this.proc = proc
    proc.stdin.on('error', () => {})
    createInterface({ input: proc.stderr }).on('line', (line) => {
      const entry = runtimeEvent(line)
      if (entry) this.log(entry)
    })
    try {
      await new Promise<void>((resolve, reject) => {
        const timer = setTimeout(() => reject(Error('timeout')), 15000)
        timer.unref()
        const closed = () => {
          clearTimeout(timer)
          if (this.proc !== proc) return
          this.proc = undefined
          this.origin = ''
          this.bearer = ''
          const wasActive = this.active
          this.active = false
          this.log('desktop event=unexpected_exit')
          reject(Error('closed'))
          if (wasActive) this.offline()
        }
        proc.once('error', closed)
        proc.once('close', closed)
        createInterface({ input: proc.stdout }).once('line', (line) => {
          clearTimeout(timer)
          if (this.proc !== proc) return reject(Error('stopped'))
          try {
            this.origin = readyOrigin(line, this.version)
            this.bearer = token
            this.active = true
            this.log('desktop event=ready')
            resolve()
          } catch {
            reject(Error('protocol'))
          }
        })
      })
    } catch (e) {
      await this.stop()
      throw e
    }
  }
  async stop() {
    if (this.stopping) return this.stopping
    const proc = this.proc
    this.active = false
    this.proc = undefined
    this.origin = ''
    this.bearer = ''
    if (!proc) return
    this.stopping = new Promise<void>((resolve) => {
      const timer = setTimeout(() => proc.kill(), 4000)
      proc.once('close', () => {
        clearTimeout(timer)
        this.log('desktop event=stopped')
        resolve()
      })
      proc.stdin.end()
    })
    await this.stopping
    this.stopping = undefined
  }
}
