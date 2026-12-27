import { beforeEach, describe, expect, it } from 'vitest'
import { initListening } from '../listening'
import {
  clearSessionStorage,
  loadSessionFromStorage,
  saveSessionToStorage,
  useRoomStore,
} from '../roomStore'

const SESSION_KEY = 'corvoicer_session'

const storedSession = {
  roomId: 'room-1',
  participantId: 'participant-1',
  inviteToken: 'invite-1',
  role: 'owner' as const,
  whipInfo: { whip_url: 'https://whip.example/1', whip_bearer_token: 'token-1' },
  streamSessionId: 'stream-session-1',
}

beforeEach(() => {
  localStorage.clear()
  useRoomStore.setState({
    state: 'NOT_CONNECTED',
    roomId: null,
    participantId: null,
    inviteToken: null,
    role: null,
    reconnecting: false,
  })
})

describe('session storage', () => {
  it('round-trips a session through saveSessionToStorage / loadSessionFromStorage', () => {
    saveSessionToStorage(storedSession)

    expect(loadSessionFromStorage()).toEqual(storedSession)
  })

  it('returns null when nothing is stored', () => {
    expect(loadSessionFromStorage()).toBeNull()
  })

  it('returns null when the stored value is not valid JSON', () => {
    localStorage.setItem(SESSION_KEY, '{not-json')

    expect(loadSessionFromStorage()).toBeNull()
  })

  it('clearSessionStorage removes the persisted session', () => {
    saveSessionToStorage(storedSession)
    expect(loadSessionFromStorage()).not.toBeNull()

    clearSessionStorage()

    expect(localStorage.getItem(SESSION_KEY)).toBeNull()
    expect(loadSessionFromStorage()).toBeNull()
  })
})

describe('roomStore session persistence', () => {
  it('setRoomInfo persists the session with empty stream fields', () => {
    initListening({ mode: 'stream' }, false, true)
    useRoomStore.getState().setRoomInfo('room-9', 'participant-9', 'member', 'invite-9')

    expect(loadSessionFromStorage()).toEqual({
      roomId: 'room-9',
      participantId: 'participant-9',
      inviteToken: 'invite-9',
      role: 'member',
      playing: true,
      whipInfo: null,
      streamSessionId: null,
    })
  })

  it('reset() clears the persisted session and returns to NOT_CONNECTED', () => {
    useRoomStore.getState().setRoomInfo('room-9', 'participant-9', 'owner')

    useRoomStore.getState().reset()

    expect(loadSessionFromStorage()).toBeNull()
    expect(useRoomStore.getState().state).toBe('NOT_CONNECTED')
    expect(useRoomStore.getState().roomId).toBeNull()
    expect(useRoomStore.getState().participantId).toBeNull()
  })
})
