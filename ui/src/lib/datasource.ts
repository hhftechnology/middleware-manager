import type { DataSource, DataSourceInput } from '@/api/datasource'

/** What the form starts from: the saved values, with secrets left blank because the server never sends them. */
export function inputFrom(source: DataSource): DataSourceInput {
  return {
    type: source.type,
    url: source.url,
    basic_auth: { username: source.basic_auth.username, password: '' },
    bearer_token: '',
  }
}

const NAMES: Record<string, string> = { pangolin: 'Pangolin', traefik: 'Traefik' }

/** A data source's name as a person reads it. */
export function sourceLabel(name: string): string {
  return NAMES[name] ?? name
}
