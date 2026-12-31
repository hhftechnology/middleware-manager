import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it } from 'vitest'

import { Toast } from '@/design-system/components/Toast'
import { fakeServer } from '@/test/server'

import { CertificateAuthority } from './CertificateAuthority'

it('keeps manual cleanup paths visible after the authority goes away, without offering an automatic retry', async () => {
  const server = fakeServer({
    'DELETE /api/mtls/ca': {
      body: { warning: 'Manual cleanup needed', folders_left: ['/data/old'], manual_folders: ['/data/old'] },
    },
  })
  const client = new QueryClient()
  const authority = {
    enabled: true,
    ca_subject: 'CN=Home Lab CA',
    certs_base_path: '/certs',
    has_ca: true,
    client_count: 0,
    ca_expiry: null,
  }
  const view = (hasCA: boolean) => (
    <QueryClientProvider client={client}>
      <Toast.Provider>
        <CertificateAuthority config={{ ...authority, has_ca: hasCA }} />
      </Toast.Provider>
    </QueryClientProvider>
  )
  const { rerender } = render(view(true))
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Delete certificate authority' }))
  const dialog = await screen.findByRole('alertdialog', { name: 'Delete the certificate authority?' })
  expect(dialog).toHaveAccessibleDescription(/mutual TLS.*disabled resources/i)
  await user.click(within(dialog).getByRole('button', { name: 'Delete certificate authority' }))
  await screen.findByRole('list', { name: 'Folders requiring manual cleanup' })

  rerender(view(false))
  const manual = screen.getByRole('list', { name: 'Folders requiring manual cleanup' })
  expect(within(manual).getByText('/data/old')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Remove leftover files' })).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Dismiss manual cleanup warning' }))
  expect(screen.queryByRole('list', { name: 'Folders requiring manual cleanup' })).not.toBeInTheDocument()
  expect(server.writes()).toEqual([{ method: 'DELETE', path: '/api/mtls/ca', body: undefined }])
})

it('keeps the authority and the open dialog, with the reason, when deleting it is refused', async () => {
  const reason = 'Resources still have mutual TLS enabled. Check active and disabled resources.'
  fakeServer({ 'DELETE /api/mtls/ca': { status: 409, body: { message: reason } } })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Toast.Provider>
        <CertificateAuthority
          config={{ enabled: true, ca_subject: 'CN=Home Lab CA', certs_base_path: '/certs', has_ca: true, client_count: 0, ca_expiry: null }}
        />
      </Toast.Provider>
    </QueryClientProvider>,
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Delete certificate authority' }))
  const dialog = await screen.findByRole('alertdialog', { name: 'Delete the certificate authority?' })
  // Yads starts a dialog that cannot be undone on its safe choice.
  await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus())
  await user.click(within(dialog).getByRole('button', { name: 'Delete certificate authority' }))
  expect(await within(dialog).findByText(reason)).toBeInTheDocument()
  expect(dialog).toBeVisible()
  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  expect(screen.getByText(/CN=Home Lab CA/)).toBeInTheDocument()
})
