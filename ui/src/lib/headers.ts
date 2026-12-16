export type HeaderLines = { ok: true; headers: Record<string, string> } | { ok: false; error: string }

/** "Name: value" per line, the way headers are written everywhere else. */
export function formatHeaderLines(headers: Record<string, string>): string {
  return Object.entries(headers)
    .map(([name, value]) => `${name}: ${value}`)
    .join('\n')
}

const TOKEN = /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/

/** Reads "Name: value" lines back, naming the first line that is not a header. */
export function parseHeaderLines(text: string): HeaderLines {
  const headers: Record<string, string> = {}
  const lines = text.split('\n')
  for (const [index, raw] of lines.entries()) {
    const line = raw.trim()
    if (line === '') continue
    const colon = line.indexOf(':')
    const name = colon > 0 ? line.slice(0, colon).trim() : ''
    if (!TOKEN.test(name)) {
      return { ok: false, error: `Line ${index + 1} is not a header. Write it as Name: value.` }
    }
    headers[name] = line.slice(colon + 1).trim()
  }
  return { ok: true, headers }
}
