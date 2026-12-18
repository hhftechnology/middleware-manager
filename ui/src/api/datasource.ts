import { z } from 'zod'

import { anyBody, request } from './client'

const sourceSchema = z.object({
  type: z.string(),
  url: z.string(),
  basic_auth: z.object({ username: z.string(), password_set: z.boolean() }),
  bearer_token_set: z.boolean(),
  /** The static configuration file this Traefik loads, when one was named. */
  static_config_path: z.string().optional(),
})
export type DataSource = z.infer<typeof sourceSchema>

const sourcesSchema = z.object({
  active_source: z.string(),
  sources: z.record(z.string(), sourceSchema),
  /** Whether Traefik must bring a provider token to read the served configuration. */
  provider_token_set: z.boolean(),
})
export type DataSources = z.infer<typeof sourcesSchema>

/** A data source as it is saved. Blank secrets keep the stored ones. */
export interface DataSourceInput {
  type: string
  url: string
  basic_auth: { username: string; password: string }
  bearer_token: string
  /** Removes the saved bearer token; a blank one otherwise keeps it. */
  clear_bearer_token?: boolean
  /** The static configuration file this Traefik loads, so a revocation is checked against its plugin build. */
  static_config_path?: string
}

const testSchema = z.discriminatedUnion('success', [
  z.object({ success: z.literal(true), message: z.string() }),
  z.object({ success: z.literal(false), error: z.string() }),
])
export type ConnectionTest = z.infer<typeof testSchema>

const path = (name: string) => `/api/datasource/${encodeURIComponent(name)}`

export const datasourceApi = {
  list: () => request('GET', '/api/datasource', sourcesSchema),
  setActive: (name: string) => request('PUT', '/api/datasource/active', anyBody, { body: { name } }),
  save: (name: string, input: DataSourceInput) => request('PUT', path(name), anyBody, { body: input }),
  /**
   * Reads the outcome from the success flag, so a failed test is an answer, not an error.
   * A bad address answers 400 and an unreachable source 502, each in the error envelope.
   */
  test: (name: string, input?: DataSourceInput) =>
    request('POST', `${path(name)}/test`, testSchema, { body: input, answers: [400, 502] }),
}
