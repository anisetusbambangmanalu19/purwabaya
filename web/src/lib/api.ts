let apiBase = '/api/v1'
let sessionHeader = ''

export type AssignPortPayload = {
  public_ip: string
  public_port: number
  local_ip: string
  local_port: number
  proto: 'tcp' | 'udp' | 'icmp' | 'any'
  dry_run?: boolean
}

export type SequenceResponse = {
  sequence: number
  dry_run: boolean
  dry_run_path?: string
}

export type DeassignResponse = {
  status: string
  cascaded: boolean
  dry_run: boolean
  dry_run_path?: string
}

export type ACLPayload = {
  public_ip: string
  source_ip?: string
  port?: number
  dry_run?: boolean
  force?: boolean
}

export type ACLResponse = {
  id: number
  dry_run: boolean
  dry_run_path?: string
}

export type ACLEntry = {
  id: number
  public_ip: string
  source_ip: string
  port: number
  action: 'whitelist' | 'blacklist'
  auto_created: boolean
  created_at: string
}

export type ManagedAssignment = {
  id: number
  type: string
  public_ip: string
  public_port: number
  local_ip: string
  local_port: number
  proto: string
  user_id: number
  created_at: string
}

export type ManagedIPSummary = {
  public_ip: string
  mode: string
  assignments: ManagedAssignment[]
  settings: {
    rate_limit_pps: number
    rate_burst: number
    logging_on: boolean
  }
}

export type StatusResponse = {
  status: string
  dry_run: boolean
  dry_run_path?: string
}

async function readResponse<T>(response: Response): Promise<T> {
  const body = await response.json().catch(() => null)

  if (!response.ok) {
    const code = body?.code ? `${body.code}: ` : ''
    const message = body?.error ?? body?.message ?? `HTTP ${response.status}`
    throw new Error(`${code}${message}`)
  }

  return body as T
}

async function apiFetch(path: string, init: RequestInit = {}): Promise<Response> {
  const headers = new Headers(init.headers)
  if (sessionHeader) headers.set('X-Session-Id', sessionHeader)
  return fetch(`${apiBase}${path}`, { ...init, headers })
}

function normalizedBaseURL(baseURL: string): string {
  const value = baseURL.trim().replace(/\/+$/, '')
  if (!value) throw new Error('API base URL wajib diisi.')
  return value
}

function encodeBase64(bytes: Uint8Array): string {
  let binary = ''
  for (const byte of bytes) binary += String.fromCharCode(byte)
  return btoa(binary)
}

async function encryptSessionID(publicKeyPEM: string, sessionID: string): Promise<string> {
  const pem = publicKeyPEM
    .replace(/-----BEGIN PUBLIC KEY-----/g, '')
    .replace(/-----END PUBLIC KEY-----/g, '')
    .replace(/\s/g, '')
  if (!pem) throw new Error('Public key PEM wajib diisi.')

  const binary = atob(pem)
  const keyBytes = Uint8Array.from(binary, (character) => character.charCodeAt(0))
  const publicKey = await crypto.subtle.importKey(
    'spki',
    keyBytes,
    { name: 'RSA-OAEP', hash: 'SHA-256' },
    false,
    ['encrypt'],
  )
  const payload = new TextEncoder().encode(JSON.stringify({ session_id: sessionID }))
  const ciphertext = await crypto.subtle.encrypt({ name: 'RSA-OAEP' }, publicKey, payload)
  return encodeBase64(new Uint8Array(ciphertext))
}

export type SessionConnection = {
  nodeID?: number
  mode: 'disabled' | 'enabled'
}

export async function connectSession(
  baseURL: string,
  mode: 'disabled' | 'enabled',
  publicKeyPEM = '',
  sessionID = '',
): Promise<SessionConnection> {
  const nextBaseURL = normalizedBaseURL(baseURL)
  let headerValue = ''
  let requestBody: string | undefined

  if (mode === 'enabled') {
    if (!sessionID.trim()) throw new Error('Session ID wajib diisi saat auth aktif.')
    headerValue = await encryptSessionID(publicKeyPEM, sessionID.trim())
    requestBody = JSON.stringify({ encrypted_session: headerValue })
  }

  const response = await fetch(`${nextBaseURL}/session`, {
    method: 'POST',
    headers: requestBody ? { 'Content-Type': 'application/json' } : undefined,
    body: requestBody,
  })
  const result = await readResponse<{ session_id?: string; node_id?: number }>(response)

  if (mode === 'disabled') {
    if (!result.session_id) throw new Error('API tidak mengembalikan session_id.')
    headerValue = result.session_id
  }

  apiBase = nextBaseURL
  sessionHeader = headerValue
  return { mode, nodeID: result.node_id }
}

export async function assignPort(
  payload: AssignPortPayload,
): Promise<SequenceResponse> {
  const response = await apiFetch('/assign/port', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
    },
    body: JSON.stringify(payload),
  })

  const body = await response.json().catch(() => null)

  if (!response.ok) {
    const code = body?.code ? `${body.code}: ` : ''
    const message = body?.error ?? body?.message ?? `HTTP ${response.status}`

    throw new Error(`${code}${message}`)
  }

  return body as SequenceResponse
}

export async function deassign(
  sequence: number,
  dryRun = false,
): Promise<DeassignResponse> {
  const response = await apiFetch('/deassign', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
    },
    body: JSON.stringify({ sequence, dry_run: dryRun }),
  })

  const body = await response.json().catch(() => null)

  if (!response.ok) {
    const code = body?.code ? `${body.code}: ` : ''
    const message = body?.error ?? body?.message ?? `HTTP ${response.status}`

    throw new Error(`${code}${message}`)
  }

  return body as DeassignResponse
}

export async function addACLEntry(
  action: 'whitelist' | 'blacklist',
  payload: ACLPayload,
): Promise<ACLResponse> {
  const response = await apiFetch(`/firewall/${action}`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
    },
    body: JSON.stringify(payload),
  })

  return readResponse<ACLResponse>(response)
}

export async function listFirewall(publicIP: string): Promise<ACLEntry[]> {
  const query = new URLSearchParams({ public_ip: publicIP })
  const response = await apiFetch(`/firewall?${query}`)

  return readResponse<ACLEntry[]>(response)
}

export async function listManagedIPs(): Promise<ManagedIPSummary[]> {
  const response = await apiFetch('/assigned')

  return readResponse<ManagedIPSummary[]>(response)
}

export async function setRateLimit(
  publicIP: string,
  rate: number,
  burst: number,
  dryRun: boolean,
): Promise<StatusResponse> {
  const response = await apiFetch('/rate-limit', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ public_ip: publicIP, rate, burst, dry_run: dryRun }),
  })

  return readResponse<StatusResponse>(response)
}

export async function setLogging(
  publicIP: string,
  enabled: boolean,
  dryRun: boolean,
): Promise<StatusResponse> {
  const response = await apiFetch('/logging', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ public_ip: publicIP, enabled, dry_run: dryRun }),
  })

  return readResponse<StatusResponse>(response)
}