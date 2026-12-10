/**
 * Pairing links add a machine to the phone app (mobile/). Its QR code scanner
 * and deep links pass them to the page, and the user can paste one in the URL
 * field of the Machines dialog. The dialog opens filled in: the user checks the
 * machine and connects, so a link alone never connects the app.
 */

export interface PairingLink {
  url: string
  token: string
  name: string
}

const MAX_NAME_LENGTH = 60

/** Build `jean://pair?url=…&token=…&name=…`, or null when the URL is not http(s). */
export function buildPairingLink(
  serverUrl: string,
  token: string,
  name = ''
): string | null {
  let url: URL
  try {
    url = new URL(serverUrl.trim())
  } catch {
    return null
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return null
  const params = new URLSearchParams({
    url: url.origin + url.pathname.replace(/\/+$/, ''),
  })
  if (token) params.set('token', token)
  const trimmedName = name.trim().slice(0, MAX_NAME_LENGTH)
  if (trimmedName) params.set('name', trimmedName)
  return `jean://pair?${params.toString()}`
}

/** Read a pairing link, or null when the text is not one. */
export function parsePairingLink(raw: string): PairingLink | null {
  let link: URL
  let server: URL
  try {
    link = new URL(raw.trim())
    if (link.protocol !== 'jean:' || link.hostname !== 'pair') return null
    server = new URL(link.searchParams.get('url') ?? '')
  } catch {
    return null
  }
  if (server.protocol !== 'http:' && server.protocol !== 'https:') return null
  return {
    url: server.origin + server.pathname.replace(/\/+$/, ''),
    token: link.searchParams.get('token') ?? '',
    name: (link.searchParams.get('name') ?? '')
      .trim()
      .slice(0, MAX_NAME_LENGTH),
  }
}
