import { z } from 'zod'

import { request } from './client'

const sessionSchema = z.object({ required: z.boolean(), authenticated: z.boolean() })
export type Session = z.infer<typeof sessionSchema>

/**
 * Signing in with the admin token. The server keeps the session in an
 * HttpOnly cookie, so the page never holds the token after it is sent.
 */
export const authApi = {
  session: () => request('GET', '/api/auth/session', sessionSchema),
  login: (token: string) => request('POST', '/api/auth/login', sessionSchema, { body: { token } }),
  logout: () => request('POST', '/api/auth/logout', sessionSchema),
}
