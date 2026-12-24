import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from './api'

interface StubResponse {
  ok: boolean
  statusText: string
  json: () => Promise<unknown>
}

// Restrict the fetch stub to the fields api.ts reads: ok, statusText and json().
const stubFetch = (response: StubResponse) => {
  const fetchMock = vi.fn().mockResolvedValue(response)
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

const okResponse = (body: unknown): StubResponse => ({
  ok: true,
  statusText: 'OK',
  json: () => Promise.resolve(body),
})

const errorResponse = (body: unknown, statusText = 'Error'): StubResponse => ({
  ok: false,
  statusText,
  json: () => Promise.resolve(body),
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('api request helper', () => {
  it('posts a JSON body and returns the parsed response', async () => {
    const joinResult = {
      room_id: 'room-1',
      participant_session_id: 'participant-1',
      livekit_token: 'lk-token',
      livekit_url: 'ws://livekit.test',
      role: 'member',
      muted_by_owner: false,
    }
    const fetchMock = stubFetch(okResponse(joinResult))

    await expect(api.joinRoom('invite-1', 'Alice')).resolves.toEqual(joinResult)

    expect(fetchMock).toHaveBeenCalledWith('/api/v1/rooms/join', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ invite_token: 'invite-1', display_name: 'Alice' }),
    })
  })

  it('sends GET requests without a body or Content-Type', async () => {
    const fetchMock = stubFetch(okResponse({ messages: [] }))

    await expect(api.getChatHistory('room-1')).resolves.toEqual({ messages: [] })

    expect(fetchMock).toHaveBeenCalledWith('/api/v1/rooms/room-1/messages', { method: 'GET' })
  })

  it('sends the chat message body including the text', async () => {
    const result = { message_id: 'm-1', persisted_at: '2026-01-01T00:00:00Z' }
    const fetchMock = stubFetch(okResponse(result))

    await expect(api.sendChatMessage('room-1', 'p-1', 'c-1', 'hello')).resolves.toEqual(result)

    expect(fetchMock).toHaveBeenCalledWith('/api/v1/rooms/room-1/messages', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ participant_session_id: 'p-1', client_message_id: 'c-1', text: 'hello' }),
    })
  })

  it('throws "<Label> failed: <message>" using the server error envelope', async () => {
    stubFetch(errorResponse({ error: { code: 'ROOM_FULL', message: 'Room is full' } }, 'Conflict'))

    await expect(api.joinRoom('invite-1', 'Alice')).rejects.toThrow('Join room failed: Room is full')
  })

  it('falls back to statusText when the error body is not JSON', async () => {
    stubFetch({
      ok: false,
      statusText: 'Bad Gateway',
      json: () => Promise.reject(new SyntaxError('Unexpected token <')),
    })

    await expect(api.joinRoom('invite-1', 'Alice')).rejects.toThrow('Join room failed: Bad Gateway')
  })

  it('falls back to statusText when the error envelope has no message', async () => {
    stubFetch(errorResponse({ error: {} }, 'Bad Request'))

    await expect(api.validateAdminToken('secret')).rejects.toThrow(
      'Validate admin token failed: Bad Request',
    )
  })

  it('uses the endpoint label in the thrown error message', async () => {
    stubFetch(errorResponse({ error: { code: 'NOT_OWNER', message: 'only the room owner can start a stream' } }, 'Forbidden'))

    await expect(api.startStream('room-1', 'p-1')).rejects.toThrow(
      'Start stream failed: only the room owner can start a stream',
    )
  })
})
