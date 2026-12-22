export function readyOrigin(line: string, version: string) {
  if (line.length > 200) throw Error('handshake')
  const data: unknown = JSON.parse(line)
  if (
    !data ||
    typeof data !== 'object' ||
    !('port' in data) ||
    typeof data.port !== 'number' ||
    !Number.isInteger(data.port) ||
    data.port < 1 ||
    data.port > 65535 ||
    !('version' in data) ||
    data.version !== version
  )
    throw Error('handshake')
  return 'http://127.0.0.1:' + data.port
}

export function inRuntime(raw: string, origin: string) {
  if (!origin) return false
  try {
    const url = new URL(raw)
    return url.protocol === 'http:' && url.origin === origin && !url.username && !url.password
  } catch {
    return false
  }
}
export function isPage(raw: string, origin: string) {
  return inRuntime(raw, origin) && new URL(raw).pathname === '/' && !new URL(raw).search
}
export function cleanChildEnv(source: NodeJS.ProcessEnv, token: string, path: string) {
  const env: NodeJS.ProcessEnv = {}
  for (const [key, value] of Object.entries(source)) {
    if (
      /^(systemroot|windir|path|temp|tmp|userprofile|localappdata|appdata|programdata|homedrive|homepath|systemdrive)$/i.test(
        key
      )
    )
      env[key] = value
  }
  return { ...env, QUOTEFLOW_DESKTOP: '1', QUOTEFLOW_DESKTOP_TOKEN: token, QUOTEFLOW_DATA: path }
}

// Only existing, structured server events are allowed into the desktop log.
export function runtimeEvent(line: string) {
  const match = line.match(
    /^(?:\d{4}\/\d{2}\/\d{2} \d{2}:\d{2}:\d{2} )?(trace_id=[a-f0-9]{32} (?:reconcile=deferred|op=[a-z_]+ status=(?:started|[a-z_]+ code=[a-z_0-9]* http=\d{1,3} duration_ms=[.\d]+ model_calls=\d+ tool_calls=\d+ stored=(?:true|false))))$/
  )
  return match?.[1]
}
