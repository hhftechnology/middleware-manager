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

function toError(status: number, body: unknown): ApiError {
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

/** A write whose answer the caller does not read. */
export const anyBody = z.unknown()

/** The message most write endpoints answer with. */
export const messageBody = z.object({ message: z.string().optional() }).passthrough()
