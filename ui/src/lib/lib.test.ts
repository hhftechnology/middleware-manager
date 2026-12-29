import { describe, expect, it } from 'vitest'

import { makeCataloguePlugin, makeDataSource, makePlugin, makeResource, makeService } from '@/test/fixtures'

import { parseAttached, parseExternalAttached } from './chain'
import { inputFrom, sourceLabel } from './datasource'
import { formatDate, isPast } from './dates'
import { formatHeaderLines, parseHeaderLines } from './headers'
import { splitList } from './lists'
import { middlewareTypeLabel } from './middlewareTypes'
import {
  CATALOGUE_PAGE,
  catalogueEntryFor,
  installedPlugins,
  matchesCatalogue,
  pageOf,
  pluginState,
  restartNotice,
  searchCatalogue,
  staticConfigNotice,
} from './plugins'
import {
  matchesQuery,
  middlewareCount,
  protections,
  readStatusFilter,
  resourceName,
  usageByMiddleware,
} from './resources'
import { isOwnService, serviceSource } from './services'
import { serviceTypeLabel } from './serviceTypes'
import { readTab } from './tabs'
import { otherTheme, startingTheme } from './theme'
import { providerOf } from './traefikNames'
import { liveStatus, matchesAny } from './traefikStatus'

describe('parseExternalAttached', () => {
  it('reads name, priority and provider, with an empty provider and bad entries left out', () => {
    expect(parseExternalAttached('crowdsec@file:150:file,auth@docker:300:,broken,x@file:high:file')).toEqual([
      { name: 'auth@docker', priority: 300, provider: '' },
      { name: 'crowdsec@file', priority: 150, provider: 'file' },
    ])
    expect(parseExternalAttached('')).toEqual([])
  })
})

describe('parseAttached', () => {
  it.each([
    { name: 'empty', value: '', want: [] },
    {
      name: 'highest priority first, then by name',
      value: 'a:Alpha:100,b:Beta:200,c:Charlie:100',
      want: [
        { id: 'b', name: 'Beta', priority: 200 },
        { id: 'a', name: 'Alpha', priority: 100 },
        { id: 'c', name: 'Charlie', priority: 100 },
      ],
    },
    { name: 'a name with a colon', value: 'x:a:b:5', want: [{ id: 'x', name: 'a:b', priority: 5 }] },
    { name: 'drops entries without three parts', value: 'x:5,:a:1', want: [] },
    { name: 'drops a priority that is not a whole number', value: 'x:a:high,y:b:1.5', want: [] },
  ])('$name', ({ value, want }) => {
    expect(parseAttached(value)).toEqual(want)
  })
})

describe('data sources', () => {
  it('starts the form with blank secrets', () => {
    const source = makeDataSource({ basic_auth: { username: 'admin', password_set: true }, bearer_token_set: true })
    expect(inputFrom(source)).toEqual({
      type: 'pangolin',
      url: 'http://pangolin:3001/api/v1',
      basic_auth: { username: 'admin', password: '' },
      bearer_token: '',
    })
  })

  it('keeps the static configuration file a Traefik named', () => {
    const source = makeDataSource({ type: 'traefik', url: 'http://traefik:8080', static_config_path: 'edge.yml' })
    expect(inputFrom(source)).toEqual({
      type: 'traefik',
      url: 'http://traefik:8080',
      basic_auth: { username: '', password: '' },
      bearer_token: '',
      static_config_path: 'edge.yml',
    })
    expect(inputFrom({ ...source, static_config_path: '' })).not.toHaveProperty('static_config_path')
  })

  it.each([
    ['pangolin', 'Pangolin'],
    ['traefik', 'Traefik'],
    ['other', 'other'],
  ])('labels %s as %s', (name, want) => {
    expect(sourceLabel(name)).toBe(want)
  })
})

describe('dates', () => {
  it.each([
    { value: null, want: '—' },
    { value: undefined, want: '—' },
    { value: '', want: '—' },
    { value: 'not a date', want: '—' },
  ])('formats $value as a dash', ({ value, want }) => {
    expect(formatDate(value)).toBe(want)
  })

  it('formats a real timestamp with its year', () => {
    expect(formatDate('2030-05-04T10:00:00Z')).toContain('2030')
  })

  const now = new Date('2026-06-01T00:00:00Z')
  it.each([
    { value: '2026-05-31T23:59:59Z', want: true },
    { value: '2026-06-01T00:00:01Z', want: false },
    { value: null, want: false },
    { value: 'garbage', want: false },
  ])('isPast($value) is $want', ({ value, want }) => {
    expect(isPast(value, now)).toBe(want)
  })

  it('compares with the current time by default', () => {
    expect(isPast('2000-01-01T00:00:00Z')).toBe(true)
  })
})

describe('header lines', () => {
  it('writes one header per line', () => {
    expect(formatHeaderLines({ 'X-One': '1', 'X-Two': 'two words' })).toBe('X-One: 1\nX-Two: two words')
  })

  it.each([
    { name: 'empty', text: '', want: { ok: true, headers: {} } },
    { name: 'blank lines skipped', text: '\nX-A: 1\n\n', want: { ok: true, headers: { 'X-A': '1' } } },
    {
      name: 'value keeps its colons',
      text: 'X-Url: http://a:1',
      want: { ok: true, headers: { 'X-Url': 'http://a:1' } },
    },
    { name: 'empty value', text: 'X-Empty:', want: { ok: true, headers: { 'X-Empty': '' } } },
    {
      name: 'no colon',
      text: 'X-A: 1\nnot a header',
      want: { ok: false, error: 'Line 2 is not a header. Write it as Name: value.' },
    },
    {
      name: 'no name',
      text: ': value',
      want: { ok: false, error: 'Line 1 is not a header. Write it as Name: value.' },
    },
    {
      name: 'a space in the name',
      text: 'Bad Name: 1',
      want: { ok: false, error: 'Line 1 is not a header. Write it as Name: value.' },
    },
  ])('$name', ({ text, want }) => {
    expect(parseHeaderLines(text)).toEqual(want)
  })
})

describe('splitList', () => {
  it.each([
    ['', []],
    ['a', ['a']],
    [' a , ,b ', ['a', 'b']],
  ])('splits %j', (value, want) => {
    expect(splitList(value)).toEqual(want)
  })
})

describe('type labels', () => {
  it.each([
    [middlewareTypeLabel, 'basicAuth', 'Basic auth'],
    [middlewareTypeLabel, 'somethingNew', 'somethingNew'],
    [serviceTypeLabel, 'loadBalancer', 'Load balancer'],
    [serviceTypeLabel, 'unknown', 'unknown'],
  ])('labels %#', (label, value, want) => {
    expect(label(value)).toBe(want)
  })
})

describe('plugins', () => {
  it.each([
    { status: 'enabled', want: { label: 'Loaded', tone: 'green' } },
    { status: 'not_loaded', want: { label: 'Waiting for a Traefik restart', tone: 'amber' } },
    { status: 'error', want: { label: 'Traefik reports an error', tone: 'red' } },
    { status: 'disabled', want: { label: 'Turned off in Traefik', tone: 'neutral' } },
    { status: 'configured', want: { label: 'In the static configuration', tone: 'neutral' } },
    { status: 'installed', want: { label: 'Set up by Traefik at its last start', tone: 'green' } },
    { status: 'referenced', want: { label: "Used in Pangolin's configuration", tone: 'neutral' } },
    { status: 'other', want: { label: 'Not reported by Traefik', tone: 'neutral' } },
  ])('describes $status', ({ status, want }) => {
    expect(pluginState(makePlugin({ status }))).toEqual(want)
  })

  it.each([
    { name: 'no plugins', statuses: [], want: null },
    { name: 'all loaded', statuses: ['enabled'], want: null },
    { name: 'one waiting', statuses: ['enabled', 'not_loaded'], want: 'Restart Traefik to load new plugins' },
    { name: 'a source that cannot tell', statuses: ['configured'], want: 'Restart Traefik after a plugin change' },
    { name: 'waiting wins', statuses: ['configured', 'not_loaded'], want: 'Restart Traefik to load new plugins' },
  ])('gives the restart notice for $name', ({ statuses, want }) => {
    const notice = restartNotice(statuses.map((status) => makePlugin({ status })))
    expect(notice?.title ?? null).toBe(want)
  })

  it('lists installed plugins by name', () => {
    const plugins = [
      makePlugin({ name: 'zeta' }),
      makePlugin({ name: 'gone', isInstalled: false }),
      makePlugin({ name: 'alpha' }),
    ]
    expect(installedPlugins(plugins).map((p) => p.name)).toEqual(['alpha', 'zeta'])
  })

  it.each([
    { query: '', want: true },
    { query: '  CROWDSEC ', want: true },
    { query: 'maxlerebourg', want: true },
    { query: 'bad ips', want: true },
    { query: 'nothing like it', want: false },
  ])('matches the catalogue on "$query"', ({ query, want }) => {
    expect(matchesCatalogue(makeCataloguePlugin(), query)).toBe(want)
  })

  it('lists every match, most starred first and by name on a tie', () => {
    const plugins = Array.from({ length: CATALOGUE_PAGE + 5 }, (_, index) =>
      makeCataloguePlugin({ id: String(index), name: `plugin-${index}`, displayName: `Plugin ${index}`, stars: index % 3 }),
    )
    const result = searchCatalogue(plugins, 'plugin')
    expect(result).toHaveLength(CATALOGUE_PAGE + 5)
    expect(result.map((p) => p.stars)).toEqual(result.map((p) => p.stars).toSorted((a, b) => b - a))
    const top = result.filter((p) => p.stars === 2).map((p) => p.displayName)
    expect(top).toEqual(top.toSorted((a, b) => a.localeCompare(b)))
    expect(searchCatalogue(plugins, 'nothing like it')).toEqual([])
  })

  it.each([
    { page: 1, size: 3, want: [1, 2, 3] },
    { page: 2, size: 3, want: [4, 5, 6] },
    { page: 4, size: 3, want: [10] },
    { page: 9, size: 3, want: [10] },
    { page: 0, size: 3, want: [1, 2, 3] },
    { page: 1, size: 20, want: [1, 2, 3, 4, 5, 6, 7, 8, 9, 10] },
  ])('takes page $page of size $size', ({ page, size, want }) => {
    const items = Array.from({ length: 10 }, (_, index) => index + 1)
    expect(pageOf(items, page, size)).toEqual(want)
    expect(pageOf([], page, size)).toEqual([])
  })

  it('finds the catalogue entry for an installed plugin by its module', () => {
    const catalogue = [
      makeCataloguePlugin({ id: 'a', import: 'github.com/fosrl/badger' }),
      makeCataloguePlugin({ id: 'b', import: 'github.com/PascalMinder/geoblock' }),
    ]
    expect(catalogueEntryFor(makePlugin({ moduleName: 'github.com/pascalminder/geoblock@v0.3.3' }), catalogue)?.id).toBe('b')
    expect(catalogueEntryFor(makePlugin({ moduleName: 'github.com/acme/other' }), catalogue)).toBeUndefined()
  })

  it.each([
    { status: undefined, want: null },
    { status: 'found' as const, want: null },
    { status: 'discovered' as const, want: 'Reading /etc/traefik/traefik_config.yml' },
    { status: 'missing' as const, want: "Traefik's static configuration is not in reach" },
    { status: 'unreadable' as const, want: "Traefik's static configuration cannot be read" },
    { status: 'unset' as const, want: 'No static configuration path is set' },
  ])('says where plugins are read from when the file is $status', ({ status, want }) => {
    const notice = staticConfigNotice({ path: '/etc/traefik/traefik.yml', effectivePath: '/etc/traefik/traefik_config.yml', status })
    expect(notice?.title ?? null).toBe(want)
  })

  it('names the paths in the missing and discovered notices', () => {
    expect(staticConfigNotice({ path: '/etc/traefik/traefik.yml', status: 'missing' })?.body).toContain('/etc/traefik/traefik.yml')
    const discovered = staticConfigNotice({ path: '/a/traefik.yml', effectivePath: '/a/traefik_config.yml', status: 'discovered' })
    expect(discovered?.type).toBe('info')
    expect(discovered?.body).toContain('/a/traefik_config.yml')
    expect(staticConfigNotice(undefined)).toBeNull()
  })
})

describe('resources', () => {
  it.each([
    ['active', 'active'],
    ['disabled', 'disabled'],
    ['all', 'all'],
    ['junk', 'active'],
    [null, 'active'],
  ])('reads the status filter %s as %s', (value, want) => {
    expect(readStatusFilter(value)).toBe(want)
  })

  it.each([
    { name: 'none', overrides: {}, want: [] },
    {
      name: 'all three',
      overrides: { mtls_enabled: true, tls_hardening_enabled: true, secure_headers_enabled: true },
      want: ['mTLS', 'TLS hardening', 'Secure headers'],
    },
  ])('lists protections: $name', ({ overrides, want }) => {
    expect(protections(makeResource(overrides))).toEqual(want)
  })

  it('counts attached middlewares', () => {
    expect(middlewareCount(makeResource({ middlewares: 'a:A:1,b:B:2' }))).toBe(2)
  })

  // CodeRabbit on PR 145: a gateway with only crowdsec@file counted 1 while
  // each of its routers showed 0.
  it('counts middlewares from other providers too', () => {
    expect(middlewareCount(makeResource({ external_middlewares: 'crowdsec@file:150:file' }))).toBe(1)
    expect(middlewareCount(makeResource({ middlewares: 'a:A:1', external_middlewares: 'crowdsec@file:150:file' }))).toBe(2)
  })

  it.each([
    { query: '', want: true },
    { query: 'APP1.example', want: true },
    { query: 'router', want: true },
    { query: 'app2', want: false },
  ])('matches "$query"', ({ query, want }) => {
    expect(matchesQuery(makeResource(), query)).toBe(want)
  })

  it('maps each middleware to the resources that use it', () => {
    const one = makeResource({ id: 'r1', middlewares: 'a:A:1,b:B:1' })
    const two = makeResource({ id: 'r2', middlewares: 'a:A:1' })
    const usage = usageByMiddleware([one, two])
    expect(usage.get('a')?.map((r) => r.id)).toEqual(['r1', 'r2'])
    expect(usage.get('b')?.map((r) => r.id)).toEqual(['r1'])
    expect(usage.has('c')).toBe(false)
  })

  it.each([
    { overrides: {}, want: 'app1.example.test' },
    { overrides: { host: '' }, want: 'app1-router' },
  ])('names a resource $want', ({ overrides, want }) => {
    expect(resourceName(makeResource(overrides))).toBe(want)
  })
})

describe('services', () => {
  it.each([
    { source_type: 'manual', own: true, label: 'Made here' },
    { source_type: 'pangolin', own: false, label: 'From Pangolin' },
    { source_type: '', own: true, label: 'Template' },
  ])('labels a service $label', ({ source_type, own, label }) => {
    const service = makeService({ source_type })
    expect(isOwnService(service)).toBe(own)
    expect(serviceSource(service)).toBe(label)
  })
})

describe('readTab', () => {
  const tabs = [
    { value: 'one', label: 'One' },
    { value: 'two', label: 'Two' },
  ] as const
  it.each([
    ['two', 'two'],
    ['nope', 'one'],
    [undefined, 'one'],
  ])('reads %s as %s', (value, want) => {
    expect(readTab(tabs, value)).toBe(want)
  })

  it('needs at least one tab', () => {
    expect(() => readTab([], 'x')).toThrow('readTab needs at least one tab')
  })
})

describe('theme', () => {
  it.each([
    { saved: 'light', dark: true, want: 'light' },
    { saved: 'dark', dark: false, want: 'dark' },
    { saved: null, dark: true, want: 'dark' },
    { saved: 'junk', dark: false, want: 'light' },
  ])('starts $want from saved=$saved dark=$dark', ({ saved, dark, want }) => {
    expect(startingTheme(saved, dark)).toBe(want)
  })

  it.each([
    ['light', 'dark'],
    ['dark', 'light'],
  ] as const)('flips %s to %s', (theme, want) => {
    expect(otherTheme(theme)).toBe(want)
  })
})

describe('Traefik names and status', () => {
  it.each([
    ['crowdsec@file', 'file'],
    ['a@b@docker', 'docker'],
    ['plain', ''],
    ['@file', ''],
    ['trailing@', ''],
  ])('provider of %s is "%s"', (name, want) => {
    expect(providerOf(name)).toBe(want)
  })

  it.each([
    ['enabled', 'Enabled', 'green'],
    ['warning', 'Warning', 'amber'],
    ['disabled', 'Disabled', 'red'],
    [undefined, 'Not reported', 'neutral'],
  ])('status %s', (status, label, tone) => {
    expect(liveStatus(status)).toEqual({ label, tone })
  })

  it.each([
    { fields: ['Alpha', undefined, null], query: '', want: true },
    { fields: ['Alpha', undefined, null], query: 'alp', want: true },
    { fields: ['Alpha', undefined, null], query: 'beta', want: false },
  ])('matchesAny "$query"', ({ fields, query, want }) => {
    expect(matchesAny(fields, query)).toBe(want)
  })
})
