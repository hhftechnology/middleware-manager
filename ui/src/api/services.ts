import { z } from 'zod'

import { anyBody, request } from './client'

export const serviceSchema = z.object({
  id: z.string(),
  name: z.string(),
  type: z.string(),
  config: z.record(z.string(), z.unknown()),
  status: z.string(),
  source_type: z.string(),
})
export type Service = z.infer<typeof serviceSchema>

export interface ServiceInput {
  name: string
  type: string
  config: Record<string, unknown>
}

const resourceServiceSchema = z.object({
  resource_id: z.string(),
  service: z.object({
    id: z.string(),
    name: z.string(),
    type: z.string(),
    config: z.unknown(),
  }),
})
export type ResourceService = z.infer<typeof resourceServiceSchema>

const created = z.object({ id: z.string() }).passthrough()
const base = (id: string) => `/api/resources/${encodeURIComponent(id)}/service`

export const servicesApi = {
  list: () => request('GET', '/api/services', z.array(serviceSchema).nullable()).then((r) => r ?? []),
  get: (id: string) => request('GET', `/api/services/${encodeURIComponent(id)}`, serviceSchema),
  create: (input: ServiceInput) => request('POST', '/api/services', created, { body: input }),
  update: (id: string, input: ServiceInput) =>
    request('PUT', `/api/services/${encodeURIComponent(id)}`, anyBody, { body: input }),
  remove: (id: string) => request('DELETE', `/api/services/${encodeURIComponent(id)}`, anyBody),

  /** The custom service on a resource, or null when it uses its own. */
  forResource: async (resourceId: string): Promise<ResourceService | null> => {
    try {
      return await request('GET', base(resourceId), resourceServiceSchema)
    } catch (error) {
      if (error instanceof Error && 'status' in error && error.status === 404) return null
      throw error
    }
  },
  assign: (resourceId: string, serviceId: string) =>
    request('POST', base(resourceId), anyBody, { body: { service_id: serviceId } }),
  unassign: (resourceId: string) => request('DELETE', base(resourceId), anyBody),
}
