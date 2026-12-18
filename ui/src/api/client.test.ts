import { afterEach, describe, expect, it, vi } from 'vitest'
import { z } from 'zod'

import { fakeServer } from '@/test/server'

import { ApiError, filenameFrom, request, requestFile, SIGNED_OUT_EVENT } from './client'

afterEach(() => {
  vi.unstubAllGlobals()
})

const thing = z.object({ id: z.string() })

async function failure(promise: Promise<unknown>): Promise<ApiError> {
  const error: unknown = await promise.then(
    () => {
      throw new Error('expected the request to fail')
    },
    (caught: unknown) => caught,
  )
  if (!(error instanceof ApiError)) throw error
  return error
}

describe('request', () => {
  it('tells the page when the server asks for a sign-in, and only then', async () => {
    fakeServer({
      'GET /api/locked': { status: 401, body: { code: 'unauthorized', message: 'Sign in with the admin token.' } },
      'GET /api/missing': { status: 404, body: { message: 'Not found' } },
    })
    const heard = vi.fn<() => void>()
    window.addEventListener(SIGNED_OUT_EVENT, heard)
    try {
      expect((await failure(request('GET', '/api/locked', thing))).status).toBe(401)
      expect(heard).toHaveBeenCalledTimes(1)
      await failure(request('GET', '/api/missing', thing))
      expect(heard).toHaveBeenCalledTimes(1)
    } finally {
      window.removeEventListener(SIGNED_OUT_EVENT, heard)
    }
  })

  it('sends JSON and reads the answer with the schema', async () => {
    const server = fakeServer({ 'POST /api/things': { body: { id: 'a' } } })
    await expect(request('POST', '/api/things', thing, { body: { name: 'x' } })).resolves.toEqual({ id: 'a' })
    expect(server.calls).toEqual([{ method: 'POST', path: '/api/things', body: { name: 'x' } }])
    const init = vi.mocked(fetch).mock.calls[0]?.[1]
    expect(init?.headers).toEqual({ Accept: 'application/json', 'Content-Type': 'application/json' })
  })

  it('sends no body or content type for a read', async () => {
    fakeServer({ 'GET /api/things/a': { body: { id: 'a' } } })
    await request('GET', '/api/things/a', thing)
    const init = vi.mocked(fetch).mock.calls[0]?.[1]
    expect(init?.body).toBeUndefined()
    expect(init?.headers).toEqual({ Accept: 'application/json' })
  })

  it('reads an empty answer as undefined', async () => {
    fakeServer({ 'DELETE /api/things/a': { status: 204 } })
    await expect(request('DELETE', '/api/things/a', z.undefined())).resolves.toBeUndefined()
  })

  it.each([
    {
      name: 'the server error shape',
      answer: { status: 409, body: { code: 'conflict', message: 'In use', request_id: 'r1' } },
      want: { message: 'In use', status: 409, code: 'conflict', requestId: 'r1' },
    },
    {
      name: 'an older error field',
      answer: { status: 400, body: { error: 'Bad name' } },
      want: { message: 'Bad name', status: 400, code: 'error', requestId: undefined },
    },
    {
      name: 'a proxy page',
      answer: { status: 502, text: '<html>Bad gateway</html>' },
      want: { message: 'The server answered with status 502.', status: 502, code: 'error', requestId: undefined },
    },
    {
      name: 'an error body with no message',
      answer: { status: 500, body: { code: 'x' } },
      want: { message: 'The server answered with status 500.', status: 500, code: 'error', requestId: undefined },
    },
    {
      name: 'a success the schema cannot read',
      answer: { status: 200, body: { nope: true } },
      want: {
        message: 'The server sent an answer for /api/x that this page cannot read.',
        status: 200,
        code: 'unexpected_response',
        requestId: undefined,
      },
    },
  ])('turns $name into an ApiError', async ({ answer, want }) => {
    fakeServer({ 'GET /api/x': answer })
    const error = await failure(request('GET', '/api/x', thing))
    expect({ message: error.message, status: error.status, code: error.code, requestId: error.requestId }).toEqual(
      want,
    )
    expect(error.name).toBe('ApiError')
  })

  it('reads a listed failure status as an answer', async () => {
    fakeServer({ 'POST /api/t': { status: 400, body: { id: 'answered' } } })
    await expect(request('POST', '/api/t', thing, { answers: [400] })).resolves.toEqual({ id: 'answered' })
  })

  it('still fails a listed status whose body is not the answer', async () => {
    fakeServer({ 'POST /api/t': { status: 400, body: { message: 'Bad url' } } })
    const error = await failure(request('POST', '/api/t', thing, { answers: [400] }))
    expect(error.message).toBe('Bad url')
    expect(error.status).toBe(400)
  })

  it('names a dropped connection', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('Failed to fetch')))
    const error = await failure(request('GET', '/api/x', thing))
    expect(error.message).toBe('Middleware Manager could not be reached.')
    expect(error.status).toBe(0)
    expect(error.code).toBe('network')
  })

  it('passes an abort through as it is', async () => {
    const abort = new DOMException('stopped', 'AbortError')
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(abort))
    await expect(request('GET', '/api/x', thing)).rejects.toBe(abort)
  })
})

describe('filenameFrom', () => {
  it.each([
    ['attachment; filename="Laptop.p12"', 'Laptop.p12'],
    ['attachment; filename=plain.p12', 'plain.p12'],
    ["attachment; filename*=utf-8''Caf%C3%A9.p12", 'Caf\u00e9.p12'],
    ["attachment; filename*=utf-8''%E0%A4.p12", 'fallback.p12'],
    ['attachment', 'fallback.p12'],
    [null, 'fallback.p12'],
  ])('reads %s', (header, name) => {
    expect(filenameFrom(header, 'fallback.p12')).toBe(name)
  })
})

describe('requestFile', () => {
  it('returns the file and the name the server gave it', async () => {
    fakeServer({
      'GET /api/file': { text: 'bytes', headers: { 'Content-Disposition': 'attachment; filename="a.p12"' } },
    })
    const file = await requestFile('/api/file', 'b.p12')
    expect(file.filename).toBe('a.p12')
    expect(await file.blob.text()).toBe('bytes')
  })

  it('sends the headers it is given, such as the client bundle download header', async () => {
    fakeServer({ 'GET /api/file': { text: 'bytes' } })
    await requestFile('/api/file', 'b.p12', { 'X-Middleware-Manager-Download': '1' })
    expect(globalThis.fetch).toHaveBeenCalledWith('/api/file', {
      method: 'GET',
      headers: { 'X-Middleware-Manager-Download': '1' },
    })
  })

  it('raises the server message on a failure', async () => {
    fakeServer({ 'GET /api/file': { status: 409, body: { code: 'conflict', message: 'taken once' } } })
    const error = await failure(requestFile('/api/file', 'b.p12'))
    expect(error.message).toBe('taken once')
    expect(error.code).toBe('conflict')
  })

  it('says when the server cannot be reached, and passes an abort through', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('down')))
    expect((await failure(requestFile('/api/file', 'b.p12'))).code).toBe('network')
    const abort = new DOMException('stopped', 'AbortError')
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(abort))
    await expect(requestFile('/api/file', 'b.p12')).rejects.toBe(abort)
  })
})
