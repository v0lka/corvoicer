import { act, renderHook, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { RejoinResult } from '../../types'
import { api } from '../../services/api'
import {
  loadSessionFromStorage,
  saveSessionToStorage,
  useRoomStore,
} from '../../stores/roomStore'
import { useStreamStore } from '../../stores/streamStore'
import { useSessionRestore } from '../useSessionRestore'

vi.mock('../../services/api', () => ({
  api: {
    rejoinRoom: vi.fn(),
  },
}))

const makeRejoinResult = (overrides: Partial<RejoinResult> = {}): RejoinResult => ({
  room_id: 'room-1',
  participant_session_id: 'participant-1',
  livekit_token: 'lk-token',
  livekit_url: 'ws://livekit.test',
  role: 'owner',
  display_name: 'Alice',
  muted_by_owner: false,
  ...overrides,
})

const seedStoredSession = (
  overrides: Partial<Parameters<typeof saveSessionToStorage>[0]> = {},
) => {
  saveSessionToStorage({
    roomId: 'room-1',
    participantId: 'participant-1',
    inviteToken: 'invite-1',
    role: 'owner',
    whipInfo: null,
    streamSessionId: null,
    ...overrides,
  })
}

const mountRestore = () => {
  const setLkParams = vi.fn()
  const setDisplayName = vi.fn()
  const view = renderHook(() => useSessionRestore(setLkParams, setDisplayName))
  return { ...view, setLkParams, setDisplayName }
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
  useStreamStore.setState({
    state: 'IDLE',
    error: null,
    whipInfo: null,
    streamSessionId: null,
  })
  vi.mocked(api.rejoinRoom).mockReset()
})

describe('useSessionRestore', () => {
  it('does nothing when no session is stored', () => {
    const { result } = mountRestore()

    expect(api.rejoinRoom).not.toHaveBeenCalled()
    expect(result.current.isRestoringSession).toBe(false)
    expect(useRoomStore.getState().state).toBe('NOT_CONNECTED')
  })

  it('rejoins the stored session and restores room state, LiveKit params and display name', async () => {
    seedStoredSession()
    vi.mocked(api.rejoinRoom).mockResolvedValue(makeRejoinResult())

    const { setLkParams, setDisplayName } = mountRestore()

    await waitFor(() => {
      expect(useRoomStore.getState().state).toBe('CONNECTED')
    })

    expect(api.rejoinRoom).toHaveBeenCalledWith('participant-1')
    expect(useRoomStore.getState()).toMatchObject({
      roomId: 'room-1',
      participantId: 'participant-1',
      role: 'owner',
      inviteToken: 'invite-1',
    })
    expect(setLkParams).toHaveBeenCalledWith({
      url: 'ws://livekit.test',
      token: 'lk-token',
      room_id: 'room-1',
    })
    expect(setDisplayName).toHaveBeenCalledWith('Alice')
    expect(useStreamStore.getState().state).toBe('IDLE')
  })

  it('restores LIVE and the stream session when the active stream is starting', async () => {
    seedStoredSession({
      whipInfo: { whip_url: 'https://whip.example/1', whip_bearer_token: 'token-1' },
    })
    vi.mocked(api.rejoinRoom).mockResolvedValue(
      makeRejoinResult({
        active_stream: { stream_session_id: 'ss-1', state: 'starting' },
      }),
    )

    mountRestore()

    await waitFor(() => {
      expect(useRoomStore.getState().state).toBe('CONNECTED')
    })

    expect(useStreamStore.getState().state).toBe('LIVE')
    expect(useStreamStore.getState().streamSessionId).toBe('ss-1')
    expect(useStreamStore.getState().whipInfo).toEqual({
      whip_url: 'https://whip.example/1',
      whip_bearer_token: 'token-1',
    })
  })

  it('restores LIVE when the active stream is active', async () => {
    seedStoredSession()
    vi.mocked(api.rejoinRoom).mockResolvedValue(
      makeRejoinResult({
        active_stream: { stream_session_id: 'ss-2', state: 'active' },
      }),
    )

    mountRestore()

    await waitFor(() => {
      expect(useRoomStore.getState().state).toBe('CONNECTED')
    })

    expect(useStreamStore.getState().state).toBe('LIVE')
    expect(useStreamStore.getState().streamSessionId).toBe('ss-2')
  })

  it('maps a non-live active stream to IDLE', async () => {
    seedStoredSession()
    vi.mocked(api.rejoinRoom).mockResolvedValue(
      makeRejoinResult({
        active_stream: { stream_session_id: 'ss-3', state: 'ended' },
      }),
    )

    mountRestore()

    await waitFor(() => {
      expect(useRoomStore.getState().state).toBe('CONNECTED')
    })

    expect(useStreamStore.getState().state).toBe('IDLE')
  })

  it('clears an invalid session when rejoin fails', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    seedStoredSession()
    vi.mocked(api.rejoinRoom).mockRejectedValue(new Error('session expired'))

    const { result } = mountRestore()

    await waitFor(() => {
      expect(loadSessionFromStorage()).toBeNull()
    })

    expect(useRoomStore.getState().state).toBe('NOT_CONNECTED')
    expect(useRoomStore.getState().roomId).toBeNull()
    expect(result.current.isRestoringSession).toBe(false)
  })

  it('reports isRestoringSession while the rejoin request is in flight', async () => {
    seedStoredSession()
    let resolveRejoin!: (value: RejoinResult) => void
    vi.mocked(api.rejoinRoom).mockReturnValue(
      new Promise<RejoinResult>((resolve) => {
        resolveRejoin = resolve
      }),
    )

    const { result } = mountRestore()

    await waitFor(() => {
      expect(result.current.isRestoringSession).toBe(true)
    })
    expect(useRoomStore.getState().state).toBe('CONNECTING')

    await act(async () => {
      resolveRejoin(makeRejoinResult())
    })

    await waitFor(() => {
      expect(result.current.isRestoringSession).toBe(false)
    })
    expect(useRoomStore.getState().state).toBe('CONNECTED')
  })

  it('restores the session only once across re-renders', async () => {
    seedStoredSession()
    vi.mocked(api.rejoinRoom).mockResolvedValue(makeRejoinResult())

    const { rerender } = mountRestore()

    await waitFor(() => {
      expect(useRoomStore.getState().state).toBe('CONNECTED')
    })

    rerender()
    rerender()

    expect(api.rejoinRoom).toHaveBeenCalledTimes(1)
  })
})
