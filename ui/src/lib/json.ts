export type JsonObject = Record<string, unknown>

export type ParseResult = { ok: true; value: JsonObject } | { ok: false; error: string }

/** Pretty prints a config object for an editor. */
export function formatJson(value: unknown): string {
  return JSON.stringify(value ?? {}, null, 2)
}

/** Reads editor text that must be a JSON object, with a message a person can act on. */
export function parseObject(text: string): ParseResult {
  if (text.trim() === '') return { ok: true, value: {} }
  let value: unknown
  try {
    value = JSON.parse(text)
  } catch (error) {
    const detail = error instanceof Error ? error.message : String(error)
    return { ok: false, error: `This is not valid JSON: ${detail}` }
  }
  if (value === null || typeof value !== 'object' || Array.isArray(value)) {
    return { ok: false, error: 'The configuration must be a JSON object, written between { and }.' }
  }
  return { ok: true, value: value as JsonObject }
}

/**
 * Reads a string map the server stores as JSON text, such as a resource's
 * custom headers. Anything that is not an object of strings reads as empty,
 * because the stored value came from this UI or from the API's own checks.
 */
export function parseStringMap(text: string): Record<string, string> {
  if (text.trim() === '') return {}
  try {
    const value: unknown = JSON.parse(text)
    if (value === null || typeof value !== 'object' || Array.isArray(value)) return {}
    return Object.fromEntries(Object.entries(value).filter((e): e is [string, string] => typeof e[1] === 'string'))
  } catch {
    return {}
  }
}

export type ListResult = { ok: true; value: unknown[] } | { ok: false; error: string }

/** Reads editor text that must be a JSON list, with a message a person can act on. */
export function parseList(text: string): ListResult {
  if (text.trim() === '') return { ok: true, value: [] }
  let value: unknown
  try {
    value = JSON.parse(text)
  } catch (error) {
    const detail = error instanceof Error ? error.message : String(error)
    return { ok: false, error: `This is not valid JSON: ${detail}` }
  }
  if (!Array.isArray(value)) {
    return { ok: false, error: 'The rules must be a JSON list, written between [ and ].' }
  }
  return { ok: true, value }
}

/** Pretty prints JSON text the server stored, or returns it as it is when it does not parse. */
export function prettyStored(text: string, empty: string): string {
  if (text.trim() === '') return empty
  try {
    return JSON.stringify(JSON.parse(text), null, 2)
  } catch {
    return text
  }
}
