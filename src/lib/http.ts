export class ApiError extends Error {
  readonly status: number
  readonly body: unknown

  constructor(message: string, status: number, body?: unknown) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.body = body
  }
}

export interface RequestJsonOptions extends RequestInit {
  timeoutMs?: number
  acceptStatuses?: number[]
}

const DEFAULT_TIMEOUT_MS = 10_000

let unauthorizedHandler: (() => void) | null = null

export function registerUnauthorizedHandler(handler: (() => void) | null): void {
  unauthorizedHandler = handler
}

export function handleUnauthorizedStatus(status: number, path?: string): void {
  if (status !== 401) return
  if (path && (path.startsWith('/auth/') || path.startsWith('/api/v1/auth/'))) {
    return
  }
  unauthorizedHandler?.()
}

export function extractErrorMessage(body: unknown, status: number, path: string): string {
  if (body && typeof body === 'object') {
    const rec = body as Record<string, unknown>
    if (typeof rec.message === 'string' && rec.message.trim()) {
      return rec.message.trim()
    }
    if (typeof rec.error === 'string' && rec.error.trim()) {
      return rec.error.trim()
    }
  }
  if (typeof body === 'string' && body.trim()) {
    return body.trim()
  }
  return `HTTP ${status} (${path})`
}

export async function requestJsonWithStatus<T>(
  url: string,
  options: RequestJsonOptions = {},
): Promise<{ status: number; data: T }> {
  if (import.meta.env.VITE_DEMO_MODE === 'true') {
    const demo = await import('./demoMock')
    return demo.handleDemoApiRequest<T>(url, options)
  }

  const {
    timeoutMs = DEFAULT_TIMEOUT_MS,
    acceptStatuses,
    headers,
    signal: externalSignal,
    ...init
  } = options

  const controller = new AbortController()
  let timedOut = false
  const timer =
    timeoutMs > 0
      ? setTimeout(() => {
          timedOut = true
          controller.abort()
        }, timeoutMs)
      : null

  const onExternalAbort = () => controller.abort()
  if (externalSignal) {
    if (externalSignal.aborted) {
      controller.abort()
    } else {
      externalSignal.addEventListener('abort', onExternalAbort, { once: true })
    }
  }

  try {
    const res = await fetch(url, {
      ...init,
      credentials: 'same-origin',
      headers: {
        Accept: 'application/json',
        ...(init.body ? { 'Content-Type': 'application/json' } : {}),
        ...(headers ?? {}),
      },
      signal: controller.signal,
    })

    const contentType = res.headers.get('content-type') ?? ''
    let parsed: unknown = null
    if (contentType.includes('application/json')) {
      parsed = await res.json().catch(() => null)
    } else {
      const text = await res.text().catch(() => '')
      parsed = text || null
    }

    const accepted =
      res.ok || (Array.isArray(acceptStatuses) && acceptStatuses.includes(res.status))
    if (!accepted) {
      handleUnauthorizedStatus(res.status, url)
      throw new ApiError(extractErrorMessage(parsed, res.status, url), res.status, parsed)
    }

    return { status: res.status, data: parsed as T }
  } catch (err) {
    if (err instanceof ApiError) throw err
    if (err instanceof DOMException && err.name === 'AbortError') {
      throw new ApiError(timedOut ? `请求超时（${url}）` : `请求已取消（${url}）`, 0)
    }
    const msg = err instanceof Error ? err.message : '网络请求失败'
    throw new ApiError(msg, 0)
  } finally {
    if (timer !== null) clearTimeout(timer)
    if (externalSignal) {
      externalSignal.removeEventListener('abort', onExternalAbort)
    }
  }
}

export async function requestJson<T>(url: string, options: RequestJsonOptions = {}): Promise<T> {
  const { data } = await requestJsonWithStatus<T>(url, options)
  return data
}
