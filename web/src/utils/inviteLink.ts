// inviteLink builds and parses shareable invite links.
//
// A link carries the raw invite token in the query string:
//   ${origin}${pathname}?token=<url-encoded raw token>
// Older/alternative links put the token in the fragment (#token=...).
// parseInviteTokenFromLocation reads ?token= first, falls back to #token=,
// and then clears the parameter from the address bar with
// history.replaceState so the raw token does not linger in browser history
// or get copied around by accident.

export interface InviteLocationLike {
  pathname: string
  search: string
  hash: string
}

export interface InviteHistoryLike {
  replaceState: (data: unknown, unused: string, url?: string | URL | null) => void
}

// buildInviteLink returns the shareable invite URL for a raw invite token.
// The token is URL-encoded through URLSearchParams.
export function buildInviteLink(token: string, origin: string, pathname: string): string {
  const params = new URLSearchParams({ token })
  return `${origin}${pathname}?${params.toString()}`
}

// tokenFromHash reads token from a fragment such as "#token=abc",
// "#token=abc&x=1" or "#/join?token=abc".
function tokenFromHash(hash: string): string | null {
  if (!hash || hash === '#') return null
  const raw = hash.startsWith('#') ? hash.slice(1) : hash
  const queryIndex = raw.indexOf('?')
  const query = queryIndex >= 0 ? raw.slice(queryIndex + 1) : raw
  return new URLSearchParams(query).get('token')
}

// stripTokenFromHash removes the token parameter from a fragment while
// keeping the rest of the fragment intact; a fragment without a token is
// returned unchanged.
function stripTokenFromHash(hash: string): string {
  if (!hash || hash === '#') return hash
  const raw = hash.startsWith('#') ? hash.slice(1) : hash
  const queryIndex = raw.indexOf('?')
  if (queryIndex >= 0) {
    const prefix = raw.slice(0, queryIndex + 1)
    const params = new URLSearchParams(raw.slice(queryIndex + 1))
    if (!params.has('token')) return hash
    params.delete('token')
    const rest = params.toString()
    return rest ? `#${prefix}${rest}` : `#${raw.slice(0, queryIndex)}`
  }
  const params = new URLSearchParams(raw)
  if (!params.has('token')) return hash
  params.delete('token')
  const rest = params.toString()
  return rest ? `#${rest}` : ''
}

function normalizeToken(value: string | null): string | null {
  if (value == null) return null
  const trimmed = value.trim()
  return trimmed ? trimmed : null
}

// parseInviteTokenFromLocation returns the invite token carried by the current
// URL (?token= takes precedence over #token=) or null when there is none.
// When a token is found, the parameter is stripped from the URL through
// history.replaceState (other query parameters and the path are preserved).
export function parseInviteTokenFromLocation(
  location: InviteLocationLike = window.location,
  history: InviteHistoryLike = window.history,
): string | null {
  const searchParams = new URLSearchParams(location.search)
  const fromSearch = normalizeToken(searchParams.get('token'))
  const fromHash = fromSearch ? null : normalizeToken(tokenFromHash(location.hash))
  const token = fromSearch ?? fromHash
  if (!token) return null

  let search = location.search
  if (searchParams.has('token')) {
    searchParams.delete('token')
    const rest = searchParams.toString()
    search = rest ? `?${rest}` : ''
  }
  const hash = stripTokenFromHash(location.hash)
  history.replaceState(null, '', `${location.pathname}${search}${hash}`)
  return token
}

// A pasted URL is data only. Never navigate to it or send a foreign URL to the API.
export function inviteCode(input: string): string {
  const value = input.trim()
  if (/^[A-Za-z0-9._~-]{1,512}$/.test(value)) return value
  try {
    const url = new URL(value)
    if (!/^https?:$/.test(url.protocol) || url.origin !== window.location.origin) return ''
    const token = url.searchParams.get('token') || tokenFromHash(url.hash)
    return token && /^[A-Za-z0-9._~-]{1,512}$/.test(token) ? token : ''
  } catch {
    return ''
  }
}
