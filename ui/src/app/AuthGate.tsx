import { useEffect, type ReactNode } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'

import { authApi } from '@/api/auth'
import { SIGNED_OUT_EVENT } from '@/api/client'
import { keys } from '@/api/keys'

import { SignIn } from './SignIn'

/**
 * Shows the sign-in form when Middleware Manager has an admin token and this
 * browser has no session, and the app otherwise. A request the server
 * refuses for want of a session, such as one made after the session ran out,
 * brings the form back.
 *
 * If the session cannot be read at all the app is shown, and each screen
 * reports its own error, rather than a sign-in the server may not need.
 */
export function AuthGate({ children }: { children: ReactNode }) {
  const client = useQueryClient()
  const session = useQuery({ queryKey: keys.session, queryFn: authApi.session, staleTime: Infinity })

  useEffect(() => {
    const signedOut = () => void client.invalidateQueries({ queryKey: keys.session })
    window.addEventListener(SIGNED_OUT_EVENT, signedOut)
    return () => window.removeEventListener(SIGNED_OUT_EVENT, signedOut)
  }, [client])

  if (session.isPending) return null
  if (session.data?.required && !session.data.authenticated) {
    return (
      <SignIn
        onSignedIn={async () => {
          // A session check still running would otherwise land after this
          // and show the sign-in form again.
          await client.cancelQueries({ queryKey: keys.session })
          client.setQueryData(keys.session, { required: true, authenticated: true })
          void client.invalidateQueries({ predicate: (query) => query.queryKey[0] !== keys.session[0] })
        }}
      />
    )
  }
  return children
}
