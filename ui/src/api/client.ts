import { z } from 'zod'

/**
 * The error every API call raises. The server answers a failure with
 * `{code, status, message, request_id}`; a body that is not that shape (a
 * proxy's HTML page, a dropped connection) still becomes one of these, so a
 * screen has one thing to show.
 */
export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly requestId: string | undefined

  constructor(message: string, status: number, code: string, requestId?: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.requestId = requestId
  }
}

const errorBody = z.object({
  code: z.string().optional(),
  message: z.string().optional(),
  error: z.string().optional(),
  request_id: z.string().optional(),
})

type Method = 'GET' | 'POST' | 'PUT' | 'DELETE'

export interface RequestOptions {
  body?: unknown
  signal?: AbortSignal
  /**
   * Failure statuses whose body is still an answer, read with the schema.
   * The data source test answers a failed test with 400 and an explicit
   * success flag; a 400 whose body is not that shape is still an error.
   */
  answers?: readonly number[]
}

async function readBody(response: Response): Promise<unknown> {
  const text = await response.text()
  if (text === '') return undefined
  try {
    return JSON.parse(text) as unknown
  } catch {
    return text
  }
}

/**
 * The event the page hears when the server asks for a sign-in: a session that
 * ran out, or one that was never made. The sign-in gate listens for it.
 */
export const SIGNED_OUT_EVENT = 'mm:signed-out'

function toError(status: number, body: unknown): ApiError {
  if (status === 401 && typeof window !== 'undefined') window.dispatchEvent(new Event(SIGNED_OUT_EVENT))
  const parsed = errorBody.safeParse(body)
  if (parsed.success) {
    const message = parsed.data.message ?? parsed.data.error
    if (message) return new ApiError(message, status, parsed.data.code ?? 'error', parsed.data.request_id)
  }
  return new ApiError(`The server answered with status ${status}.`, status, 'error')
}

/**
 * Sends one request and checks the answer against `schema`. A response the
 * schema rejects is an error, not a value: a screen that renders a shape it
 * did not expect shows the wrong thing silently, which is worse than a
 * message saying the server and the UI disagree.
 */
export async function request<T>(
  method: Method,
  path: string,
  schema: z.ZodType<T>,
  options: RequestOptions = {},
): Promise<T> {
  const init: RequestInit = { method, signal: options.signal, headers: { Accept: 'application/json' } }
  if (options.body !== undefined) {
    init.body = JSON.stringify(options.body)
    init.headers = { ...init.headers, 'Content-Type': 'application/json' }
  }

  let response: Response
  try {
    response = await fetch(path, init)
  } catch (cause) {
    if (cause instanceof DOMException && cause.name === 'AbortError') throw cause
    throw new ApiError('Middleware Manager could not be reached.', 0, 'network')
  }

  const body = await readBody(response)
  const answered = response.ok || (options.answers?.includes(response.status) ?? false)
  if (!answered) throw toError(response.status, body)

  const parsed = schema.safeParse(body)
  if (!parsed.success) {
    if (!response.ok) throw toError(response.status, body)
    throw new ApiError(
      `The server sent an answer for ${path} that this page cannot read.`,
      response.status,
      'unexpected_response',
    )
  }
  return parsed.data
}

/** A file the server sent, with the name it asked the browser to save it under. */
export interface ServerFile {
  blob: Blob
  filename: string
}

/**
 * Reads the file name from a Content-Disposition header: the encoded
 * `filename*` form when present, otherwise the plain `filename`.
 */
export function filenameFrom(header: string | null, fallback: string): string {
  if (!header) return fallback
  const encoded = /filename\*\s*=\s*[^']*'[^']*'([^;]+)/i.exec(header)
  if (encoded?.[1]) {
    try {
      return decodeURIComponent(encoded[1].trim())
    } catch {
      return fallback
    }
  }
  const plain = /filename\s*=\s*("([^"]*)"|[^;]+)/i.exec(header)
  const name = plain?.[2] ?? plain?.[1]
  return name ? name.trim() : fallback
}

/**
 * Fetches a file. A failure is an ApiError read from the server's envelope,
 * as for every other call, so a screen shows the server's own message.
 */
export async function requestFile(
  path: string,
  fallbackName: string,
  headers?: Record<string, string>,
): Promise<ServerFile> {
  let response: Response
  try {
    response = await fetch(path, headers ? { method: 'GET', headers } : { method: 'GET' })
  } catch (cause) {
    if (cause instanceof DOMException && cause.name === 'AbortError') throw cause
    throw new ApiError('Middleware Manager could not be reached.', 0, 'network')
  }
  if (!response.ok) throw toError(response.status, await readBody(response))
  const blob = await response.blob()
  return { blob, filename: filenameFrom(response.headers.get('Content-Disposition'), fallbackName) }
}

/** A write whose answer the caller does not read. */
export const anyBody = z.unknown()
