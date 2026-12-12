import { z } from 'zod'

import { anyBody, request } from './client'

const configSchema = z.record(z.string(), z.unknown())

export const middlewareSchema = z.object({
  id: z.string(),
  name: z.string(),
  type: z.string(),
  config: configSchema,
})
export type Middleware = z.infer<typeof middlewareSchema>

export interface MiddlewareInput {
  name: string
  type: string
  config: Record<string, unknown>
}

const created = z.object({ id: z.string() }).passthrough()

export const middlewaresApi = {
  list: () => request('GET', '/api/middlewares', z.array(middlewareSchema).nullable()).then((r) => r ?? []),
  get: (id: string) => request('GET', `/api/middlewares/${encodeURIComponent(id)}`, middlewareSchema),
  create: (input: MiddlewareInput) => request('POST', '/api/middlewares', created, { body: input }),
  update: (id: string, input: MiddlewareInput) =>
    request('PUT', `/api/middlewares/${encodeURIComponent(id)}`, anyBody, { body: input }),
  remove: (id: string) => request('DELETE', `/api/middlewares/${encodeURIComponent(id)}`, anyBody),
}
