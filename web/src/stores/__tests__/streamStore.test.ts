import { beforeEach, describe, expect, it } from 'vitest'
import type { StreamState } from '../../types'
import { useStreamStore } from '../streamStore'
import { loadSessionFromStorage, saveSessionToStorage } from '../roomStore'

// The documented client stream state machine (specs/domains/streaming/stream-states.md):
// IDLE -> PROVISIONING -> AWAITING_STREAM -> LIVE -> STOPPING -> IDLE, with FAILED reachable
// from AWAITING_STREAM/LIVE and cleared only by a new start attempt or reset().
const TRANSITION_SEQUENCE: StreamState[] = [
  'IDLE',
  'PROVISIONING',
  'AWAITING_STREAM',
  'LIVE',
  'STOPPING',
  'FAILED',
]

const seedStoredSession = () =>
  saveSessionToStorage({
    roomId: 'room-1',
    participantId: 'participant-1',
    inviteToken: 'invite-1',
    role: 'owner',
    whipInfo: null,
    streamSessionId: null,
  })

beforeEach(() => {
  localStorage.clear()
  useStreamStore.setState({
    state: 'IDLE',
    error: null,
    whipInfo: null,
    streamSessionId: null,
  })
})

describe('streamStore state machine', () => {
  it('walks the full IDLE -> PROVISIONING -> AWAITING_STREAM -> LIVE -> STOPPING -> FAILED sequence', () => {
    expect(useStreamStore.getState().state).toBe('IDLE')

    const observed: StreamState[] = [useStreamStore.getState().state]
    for (const next of TRANSITION_SEQUENCE.slice(1)) {
      useStreamStore.getState().setState(next)
      observed.push(useStreamStore.getState().state)
    }

    expect(observed).toEqual(TRANSITION_SEQUENCE)
  })

  it('returns to IDLE and clears the error when setState(IDLE) is applied', () => {
    useStreamStore.getState().setError('boom')
    useStreamStore.getState().setState('FAILED')

    useStreamStore.getState().setState('IDLE')

    expect(useStreamStore.getState().state).toBe('IDLE')
    expect(useStreamStore.getState().error).toBeNull()
  })

  it('keeps the error across non-reset transitions and clears it on a new start attempt', () => {
    useStreamStore.getState().setError('boom')
    useStreamStore.getState().setState('FAILED')

    useStreamStore.getState().setState('LIVE')
    expect(useStreamStore.getState().error).toBe('boom')

    useStreamStore.getState().setState('PROVISIONING')
    expect(useStreamStore.getState().error).toBeNull()
  })

  it('reset() returns the machine to IDLE and drops all stream info', () => {
    useStreamStore.getState().setState('LIVE')
    useStreamStore.getState().setError('stream failed')
    useStreamStore.getState().setStreamStartInfo('stream-session-1', {
      whip_url: 'https://whip.example/1',
      whip_bearer_token: 'token-1',
    })

    useStreamStore.getState().reset()

    const state = useStreamStore.getState()
    expect(state.state).toBe('IDLE')
    expect(state.error).toBeNull()
    expect(state.whipInfo).toBeNull()
    expect(state.streamSessionId).toBeNull()
  })
})

describe('streamStore persistence', () => {
  it('persists whipInfo and streamSessionId into the stored session on setStreamStartInfo', () => {
    seedStoredSession()

    useStreamStore.getState().setStreamStartInfo('stream-session-1', {
      whip_url: 'https://whip.example/1',
      whip_bearer_token: 'token-1',
    })

    expect(useStreamStore.getState().streamSessionId).toBe('stream-session-1')
    expect(useStreamStore.getState().whipInfo).toEqual({
      whip_url: 'https://whip.example/1',
      whip_bearer_token: 'token-1',
    })
    expect(loadSessionFromStorage()).toEqual({
      roomId: 'room-1',
      participantId: 'participant-1',
      inviteToken: 'invite-1',
      role: 'owner',
      whipInfo: { whip_url: 'https://whip.example/1', whip_bearer_token: 'token-1' },
      streamSessionId: 'stream-session-1',
    })
  })

  it('keeps the other persisted stream field when setWhipInfo or setStreamSessionId is used alone', () => {
    seedStoredSession()
    useStreamStore.getState().setStreamSessionId('stream-session-1')

    useStreamStore.getState().setWhipInfo({ whip_url: 'https://whip.example/2', whip_bearer_token: 'token-2' })

    expect(loadSessionFromStorage()).toMatchObject({
      roomId: 'room-1',
      streamSessionId: 'stream-session-1',
      whipInfo: { whip_url: 'https://whip.example/2', whip_bearer_token: 'token-2' },
    })

    useStreamStore.getState().setStreamSessionId('stream-session-2')

    expect(loadSessionFromStorage()).toMatchObject({
      roomId: 'room-1',
      streamSessionId: 'stream-session-2',
      whipInfo: { whip_url: 'https://whip.example/2', whip_bearer_token: 'token-2' },
    })
  })

  it('reset() clears whipInfo and streamSessionId from the stored session but keeps the room identity', () => {
    seedStoredSession()
    useStreamStore.getState().setStreamStartInfo('stream-session-1', {
      whip_url: 'https://whip.example/3',
      whip_bearer_token: 'token-3',
    })

    useStreamStore.getState().reset()

    expect(loadSessionFromStorage()).toEqual({
      roomId: 'room-1',
      participantId: 'participant-1',
      inviteToken: 'invite-1',
      role: 'owner',
      whipInfo: null,
      streamSessionId: null,
    })
  })

  it('does not create a stored session when none exists', () => {
    useStreamStore.getState().setStreamStartInfo('stream-session-1', {
      whip_url: 'https://whip.example/4',
      whip_bearer_token: 'token-4',
    })

    expect(loadSessionFromStorage()).toBeNull()
    expect(useStreamStore.getState().streamSessionId).toBe('stream-session-1')
  })
})
