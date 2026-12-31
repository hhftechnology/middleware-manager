import { parseList, parseObject, type JsonObject, type ListResult, type ParseResult } from './json'

const nanos: Record<string, number> = {
  h: 3.6e12, m: 6e10, s: 1e9, ms: 1e6, us: 1e3, 'µs': 1e3, 'μs': 1e3, ns: 1,
}

// A blank override inherits the default. Go parses a duration as a sequence
// of decimal values with units, for example 1h30m or 0.5s.
export function validMTLSRefresh(text: string): boolean {
  const value = text.trim()
  if (!value) return true
  let offset = value.startsWith('+') ? 1 : 0
  let total = 0
  const part = /(\d+(?:\.\d*)?|\.\d+)(ms|[uµμ]s|ns|h|m|s)/y
  while (offset < value.length) {
    part.lastIndex = offset
    const match = part.exec(value)
    if (!match) return false
    total += Math.floor(Number(match[1]) * nanos[match[2]])
    offset = part.lastIndex
  }
  // Go enforces the exact int64 boundary, including the last nanosecond.
  return total > 0 && total <= 2 ** 63
}

function object(value: unknown): value is JsonObject {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
}

// The server also checks CIDRs, Go regular expressions and template syntax.
function ruleProblem(rule: unknown): string | undefined {
  if (!object(rule)) return 'Each rule must be a JSON object.'
  switch (rule.type) {
    case 'allOf':
    case 'anyOf':
    case 'noneOf':
      if (!Array.isArray(rule.rules) || !rule.rules.length) return 'Each group needs at least one rule.'
      for (const child of rule.rules) {
        const problem = ruleProblem(child)
        if (problem) return problem
      }
      break
    case 'header':
      if (!object(rule.headers) || !Object.keys(rule.headers).length) return 'A header rule needs at least one header.'
      if (Object.entries(rule.headers).some(([name, value]) => !name || typeof value !== 'string' || !value)) {
        return 'Give each header a name and a pattern.'
      }
      break
    case 'ipRange':
      if (rule.addInterface !== true && (!Array.isArray(rule.ranges) || !rule.ranges.length)) {
        return 'List at least one CIDR in ranges or enable addInterface.'
      }
      break
    default:
      return 'Use a header, ipRange, allOf, anyOf or noneOf rule.'
  }
}

export function parseMTLSRules(text: string): ListResult {
  const result = parseList(text)
  if (!result.ok) return result
  for (const [index, rule] of result.value.entries()) {
    const error = ruleProblem(rule)
    if (error) return { ok: false, error: `Rule ${index + 1}. ${error}` }
  }
  return result
}

export function parseMTLSExternal(text: string): ParseResult {
  const result = parseObject(text)
  if (!result.ok) return result
  const data = result.value
  if (data.headers !== undefined && data.headers !== null && (!object(data.headers) || Object.values(data.headers).some((v) => typeof v !== 'string'))) {
    return { ok: false, error: 'Use a JSON object with text values for external data headers.' }
  }
  if (Object.keys(data).every((key) => key === 'headers' && !Object.keys(data.headers ?? {}).length)) return result
  if (data.skipTlsVerify !== undefined && data.skipTlsVerify !== false) {
    return { ok: false, error: 'External data requires TLS certificate verification.' }
  }
  if ([data.caFile, data.dataKey].some((v) => v !== undefined && typeof v !== 'string')) {
    return { ok: false, error: 'Use text for caFile and dataKey.' }
  }
  const url = typeof data.url === 'string' && /^https:\/\//i.test(data.url) ? URL.parse(data.url) : null
  if (!url?.hostname || url.username || url.password || url.port === '0') {
    return { ok: false, error: 'Use an HTTPS URL without embedded credentials for external data.' }
  }
  return result
}
