import type { DataSource, DataSourceInput } from '@/api/datasource'

/** What the form starts from: the saved values, with secrets left blank because the server never sends them. */
export function inputFrom(source: DataSource): DataSourceInput {
  const input: DataSourceInput = {
    type: source.type,
    url: source.url,
    basic_auth: { username: source.basic_auth.username, password: '' },
    bearer_token: '',
  }
  // A save replaces the whole source, so a file named before goes back too.
  if (source.static_config_path !== undefined && source.static_config_path !== '') {
    input.static_config_path = source.static_config_path
  }
  return input
}

const NAMES: Record<string, string> = { pangolin: 'Pangolin', traefik: 'Traefik' }

/** A data source's name as a person reads it. */
export function sourceLabel(name: string): string {
  return NAMES[name] ?? name
}
