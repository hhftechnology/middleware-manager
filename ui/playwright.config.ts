import { randomUUID } from 'node:crypto'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { defineConfig, devices } from '@playwright/test'

import { adminToken } from './e2e-token'

const port = process.env.E2E_PORT ?? '3466'
const baseURL = `http://127.0.0.1:${port}`
// Workers and the test server need to agree on this run's private path.
const certsRoot = process.env.E2E_CERTS_ROOT ??= join(tmpdir(), `mm-e2e-certs-${randomUUID()}`)

/**
 * The browser tests run against the real manager binary and a fake upstream,
 * both started by e2e/serve.mjs. The flows change shared data, so they run
 * one at a time, once in each theme.
 */
export default defineConfig({
  testDir: './e2e',
  fullyParallel: false,
  workers: 1,
  forbidOnly: !!process.env.CI,
  retries: 0,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: {
    baseURL,
    extraHTTPHeaders: { Authorization: `Bearer ${adminToken}` },
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [
    { name: 'light', use: { ...devices['Desktop Chrome'], colorScheme: 'light' } },
    { name: 'dark', use: { ...devices['Desktop Chrome'], colorScheme: 'dark' } },
  ],
  webServer: {
    command: 'node e2e/serve.mjs',
    url: `${baseURL}/ready`,
    reuseExistingServer: false,
    timeout: 180_000,
    env: { E2E_PORT: port, E2E_CERTS_ROOT: certsRoot, E2E_ADMIN_TOKEN: adminToken, ADMIN_TOKEN_FILE: '' },
  },
})
