import { describe, expect, it, vi } from 'vitest'
import { buildInviteLink, parseInviteTokenFromLocation } from './inviteLink'
import type { InviteLocationLike } from './inviteLink'

const makeLocation = (overrides: Partial<InviteLocationLike> = {}): InviteLocationLike => ({
  pathname: '/',
  search: '',
  hash: '',
  ...overrides,
})

describe('parseInviteTokenFromLocation', () => {
  it('reads the token from the query string and replaces the URL without it', () => {
    const history = { replaceState: vi.fn() }

    const token = parseInviteTokenFromLocation(makeLocation({ search: '?token=invite-1' }), history)

    expect(token).toBe('invite-1')
    expect(history.replaceState).toHaveBeenCalledWith(null, '', '/')
  })

  it('keeps other query parameters when stripping the token', () => {
    const history = { replaceState: vi.fn() }

    const token = parseInviteTokenFromLocation(
      makeLocation({ search: '?foo=1&token=invite-1&bar=2' }),
      history,
    )

    expect(token).toBe('invite-1')
    expect(history.replaceState).toHaveBeenCalledWith(null, '', '/?foo=1&bar=2')
  })

  it('decodes a URL-encoded token', () => {
    const history = { replaceState: vi.fn() }

    const token = parseInviteTokenFromLocation(makeLocation({ search: '?token=a%2Bb%3D' }), history)

    expect(token).toBe('a+b=')
    expect(history.replaceState).toHaveBeenCalledWith(null, '', '/')
  })

  it('reads the token from the hash when the query string has none', () => {
    const history = { replaceState: vi.fn() }

    const token = parseInviteTokenFromLocation(makeLocation({ hash: '#token=invite-hash' }), history)

    expect(token).toBe('invite-hash')
    expect(history.replaceState).toHaveBeenCalledWith(null, '', '/')
  })

  it('prefers the query-string token over the hash token and strips both', () => {
    const history = { replaceState: vi.fn() }

    const token = parseInviteTokenFromLocation(
      makeLocation({ search: '?token=from-search', hash: '#token=from-hash' }),
      history,
    )

    expect(token).toBe('from-search')
    expect(history.replaceState).toHaveBeenCalledWith(null, '', '/')
  })

  it('keeps the rest of a hash fragment, including hash routes', () => {
    const history = { replaceState: vi.fn() }

    const token = parseInviteTokenFromLocation(
      makeLocation({ hash: '#/join?token=invite-hash&x=1' }),
      history,
    )

    expect(token).toBe('invite-hash')
    expect(history.replaceState).toHaveBeenCalledWith(null, '', '/#/join?x=1')
  })

  it('returns null and leaves the URL untouched when there is no token', () => {
    const history = { replaceState: vi.fn() }

    const token = parseInviteTokenFromLocation(makeLocation({ search: '?foo=1', hash: '#bar' }), history)

    expect(token).toBeNull()
    expect(history.replaceState).not.toHaveBeenCalled()
  })

  it('treats an empty or blank token as absent', () => {
    const history = { replaceState: vi.fn() }

    expect(parseInviteTokenFromLocation(makeLocation({ search: '?token=' }), history)).toBeNull()
    expect(parseInviteTokenFromLocation(makeLocation({ hash: '#token=%20' }), history)).toBeNull()
    expect(history.replaceState).not.toHaveBeenCalled()
  })

  it('cleans the real browser URL through window.history', () => {
    window.history.replaceState(null, '', '/?token=invite-url')

    expect(parseInviteTokenFromLocation()).toBe('invite-url')
    expect(window.location.pathname).toBe('/')
    expect(window.location.search).toBe('')
    expect(window.location.hash).toBe('')
  })
})

describe('buildInviteLink', () => {
  it('builds origin + pathname + ?token= with the token URL-encoded', () => {
    expect(buildInviteLink('invite+1=', 'https://corvoicer.test', '/')).toBe(
      'https://corvoicer.test/?token=invite%2B1%3D',
    )
    expect(buildInviteLink('abc_DEF-123', 'http://localhost:3000', '/app/')).toBe(
      'http://localhost:3000/app/?token=abc_DEF-123',
    )
  })

  it('round-trips through parseInviteTokenFromLocation', () => {
    const link = buildInviteLink('invite+1=', 'https://corvoicer.test', '/')
    const url = new URL(link)
    const history = { replaceState: vi.fn() }

    const token = parseInviteTokenFromLocation(
      { pathname: url.pathname, search: url.search, hash: url.hash },
      history,
    )

    expect(token).toBe('invite+1=')
    expect(history.replaceState).toHaveBeenCalledWith(null, '', '/')
  })
})
