// Starts what the browser tests run against: the fake upstream (Pangolin,
// the Traefik API and the plugin catalogue) and the real manager binary,
// built from this checkout and pointed at a fresh data folder. It serves the
// built UI from ui/dist, so run `pnpm build` first.
//
// Playwright starts this as its web server. It can also be run by hand to
// look at the UI on fixed data: `node e2e/serve.mjs`.
import { execFileSync, spawn } from 'node:child_process'
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { basename, dirname, join, resolve } from 'node:path'
import { createInterface } from 'node:readline'
import { fileURLToPath } from 'node:url'

const ui = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const repo = resolve(ui, '..')
const port = process.env.E2E_PORT ?? '3466'
const upstreamAddr = process.env.E2E_UPSTREAM_ADDR ?? '127.0.0.1:3467'

const work = mkdtempSync(join(tmpdir(), 'mm-e2e-'))
// Only clean up a directory this process exclusively created. Never use or
// clear a path outside the temporary directory supplied by the test config.
const requestedRoot = process.env.E2E_CERTS_ROOT
if (requestedRoot && (dirname(resolve(requestedRoot)) !== resolve(tmpdir()) ||
  !/^mm-e2e-certs-[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/.test(basename(requestedRoot)))) {
  throw new Error('E2E_CERTS_ROOT must be a generated test directory directly under the system temp directory')
}
const certsRoot = requestedRoot ? resolve(requestedRoot) : join(work, 'certs-root')
mkdirSync(certsRoot, { mode: 0o700 })
const bin = join(work, 'bin')

function build(output, pkg) {
  execFileSync('go', ['build', '-o', output, pkg], { cwd: repo, stdio: 'inherit' })
}

build(join(bin, 'manager'), '.')
build(join(bin, 'fakeupstream'), './internal/testutil/fakeupstream/cmd/fakeupstream')

const staticConfig = join(work, 'traefik', 'traefik.yml')
mkdirSync(dirname(staticConfig), { recursive: true })
// Badger is declared by hand, the way Pangolin's installer and an operator's
// own traefik.yml add it, so the Plugins page shows a plugin it never installed.
writeFileSync(
  staticConfig,
  'entryPoints:\n  web:\n    address: ":80"\n\n' +
    'experimental:\n  plugins:\n    badger:\n      moduleName: "github.com/fosrl/badger"\n      version: "v1.8.0"\n',
)

const children = []

function stop(code) {
  for (const child of children) {
    child.kill('SIGTERM')
  }
  rmSync(work, { recursive: true, force: true })
  rmSync(certsRoot, { recursive: true, force: true })
  process.exit(code)
}

process.on('SIGINT', () => stop(0))
process.on('SIGTERM', () => stop(0))

const upstream = spawn(join(bin, 'fakeupstream'), ['-addr', upstreamAddr], {
  stdio: ['ignore', 'pipe', 'inherit'],
})
children.push(upstream)

// The fake prints its address as its first line once it listens.
const [base] = await new Promise((done) => {
  createInterface({ input: upstream.stdout }).once('line', (line) => done([line.trim()]))
})

const manager = spawn(join(bin, 'manager'), [], {
  stdio: 'inherit',
  env: {
    ...process.env,
    PORT: port,
    DB_PATH: join(work, 'mm.db'),
    CONFIG_DIR: join(work, 'config'),
    TRAEFIK_CONF_DIR: join(work, 'conf'),
    UI_PATH: join(ui, 'dist'),
    MTLS_CERTS_ROOT: certsRoot,
    TRAEFIK_STATIC_CONFIG_PATH: staticConfig,
    PANGOLIN_API_URL: `${base}/api/v1`,
    TRAEFIK_API_URL: base,
    PLUGIN_CATALOGUE_URL: `${base}/plugin-catalogue`,
    ALLOW_LOCAL_DATA_SOURCES: 'true',
    CHECK_INTERVAL_SECONDS: '1',
    LOG_LEVEL: 'warn',
    ADMIN_TOKEN: process.env.E2E_ADMIN_TOKEN ?? 'e2e-admin-token-0123456789',
    // A token file from the caller's environment would win over the token
    // the tests send, so the test manager never reads one.
    ADMIN_TOKEN_FILE: '',
  },
})
children.push(manager)

for (const child of children) {
  child.on('exit', (code) => stop(code ?? 1))
}
