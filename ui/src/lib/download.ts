let previous: string | undefined

/**
 * Hands a file to the browser to save. The link is made, pressed and taken
 * away at once. Some browsers read the file after the press returns, so the
 * file's address is released at the next save rather than straight away;
 * at most one file is held this way.
 */
export function saveFile(blob: Blob, filename: string): void {
  if (previous) URL.revokeObjectURL(previous)
  const url = URL.createObjectURL(blob)
  previous = url
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.append(link)
  link.click()
  link.remove()
}
