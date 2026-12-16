import '@fontsource/inter/400.css'
import '@fontsource/inter/600.css'
import '@fontsource/inter/700.css'
import '@fontsource-variable/geist-mono'
import './index.css'

import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { QueryClientProvider } from '@tanstack/react-query'
import { RouterProvider } from 'react-router'

import { AuthGate } from '@/app/AuthGate'
import { createQueryClient } from '@/app/queryClient'
import { createAppRouter } from '@/app/router'
import { Toast } from '@/design-system/components/Toast'

const root = document.getElementById('root')
if (!root) throw new Error('The page has no #root element to mount into.')

createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={createQueryClient()}>
      <Toast.Provider>
        <AuthGate>
          <RouterProvider router={createAppRouter()} />
        </AuthGate>
      </Toast.Provider>
    </QueryClientProvider>
  </StrictMode>,
)
