/** The provider in a full Traefik name: "file" for "crowdsec@file", empty when there is none. */
export function providerOf(name: string): string {
  const at = name.lastIndexOf('@')
  return at > 0 && at < name.length - 1 ? name.slice(at + 1) : ''
}
