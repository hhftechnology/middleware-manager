import { vi } from 'vitest'

/** One answer from the fake server: a status and a JSON body, or raw text. */
export interface Answer {
  status?: number
  body?: unknown
  text?: string
  headers?: Record<string, string>
}

/** What a route answers with: a fixed answer, or one worked out from the request body. */
export type Route = Answer | ((body: unknown) => Answer)

export interface Call {
  method: string
  path: string
  body: unknown
}

/**
 * Stands in for the Go server: each "METHOD /path" key answers with its
 * route, and every request is recorded so a test can check what was sent.
 * A request nobody planned for fails the test with its method and path, so
 * a screen that calls more than it should is caught.
 */
export function fakeServer(routes: Record<string, Route>) {
  const calls: Call[] = []
  const table = new Map(Object.entries(routes))

  const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
    const method = init?.method ?? 'GET'
    const path = typeof input === 'string' ? input : input instanceof URL ? input.pathname + input.search : input.url
    const body: unknown = typeof init?.body === 'string' ? JSON.parse(init.body) : undefined
    calls.push({ method, path, body })
    const route = table.get(`${method} ${path}`)
    if (route === undefined) throw new Error(`No fake route for ${method} ${path}`)
    const answer = typeof route === 'function' ? route(body) : route
    const text = answer.text ?? (answer.body === undefined ? '' : JSON.stringify(answer.body))
    return new Response(text === '' ? null : text, { status: answer.status ?? 200, headers: answer.headers })
  })
  vi.stubGlobal('fetch', fetchMock)

  return {
    calls,
    /** Changes or adds a route while a test runs, such as the list after a save. */
    set(key: string, route: Route) {
      table.set(key, route)
    },
    /** The requests that changed something, in order. */
    writes(): Call[] {
      return calls.filter((call) => call.method !== 'GET')
    },
    /** Every request from the first change on, as "METHOD path". */
    sinceFirstWrite(): string[] {
      const first = calls.findIndex((call) => call.method !== 'GET')
      return first === -1 ? [] : calls.slice(first).map((call) => `${call.method} ${call.path}`)
    },
  }
}
