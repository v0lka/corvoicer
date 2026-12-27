import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { RejoinResult } from '../../types'
import { api, ApiError } from '../../services/api'
import { loadSessionFromStorage, saveSessionToStorage, useRoomStore } from '../../stores/roomStore'
import { useListening } from '../../stores/listening'
import { useStreamStore } from '../../stores/streamStore'
import { useSessionActions } from '../useSessionActions'
import { useSessionRestore } from '../useSessionRestore'

vi.mock('../../services/api', async (importOriginal) => ({
  ApiError: (await importOriginal<typeof import('../../services/api')>()).ApiError,
  api: { rejoinRoom: vi.fn(), leaveRoom: vi.fn(), stopStream: vi.fn() },
}))

vi.mock('../../utils/logger', () => ({ logger: { error: vi.fn(), warn: vi.fn(), debug: vi.fn() } }))

afterEach(() => {
  vi.useRealTimers()
})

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

const seedStoredSession = (overrides: Partial<Parameters<typeof saveSessionToStorage>[0]> = {}) => {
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
    recovery: null,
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
  vi.resetAllMocks()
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

  it.each(['owner', 'member'] as const)('restores matching credentials after rejoin as %s', async (role) => {
    seedStoredSession({
      streamSessionId: 'ss-1',
      whipInfo: { whip_url: 'https://whip.example/1', whip_bearer_token: 'token-1' },
    })
    vi.mocked(api.rejoinRoom).mockResolvedValue(
      makeRejoinResult({
        role,
        active_stream: { stream_session_id: 'ss-1', state: 'starting' },
      })
    )

    mountRestore()

    await waitFor(() => {
      expect(useRoomStore.getState().state).toBe('CONNECTED')
    })

    expect(useStreamStore.getState().state).toBe('AWAITING_STREAM')
    expect(useStreamStore.getState().streamSessionId).toBe('ss-1')
    expect(useStreamStore.getState().whipInfo).toEqual({
      whip_url: 'https://whip.example/1',
      whip_bearer_token: 'token-1',
    })
  })

  it('waits for signal when the active stream is active', async () => {
    seedStoredSession()
    vi.mocked(api.rejoinRoom).mockResolvedValue(
      makeRejoinResult({
        active_stream: { stream_session_id: 'ss-2', state: 'active' },
      })
    )

    mountRestore()

    await waitFor(() => {
      expect(useRoomStore.getState().state).toBe('CONNECTED')
    })

    expect(useStreamStore.getState().state).toBe('AWAITING_STREAM')
    expect(useStreamStore.getState().streamSessionId).toBe('ss-2')
  })

  it('maps a non-live active stream to IDLE', async () => {
    seedStoredSession()
    vi.mocked(api.rejoinRoom).mockResolvedValue(
      makeRejoinResult({
        active_stream: { stream_session_id: 'ss-3', state: 'ended' },
      })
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
    vi.mocked(api.rejoinRoom).mockRejectedValue(new ApiError('session expired', 410, 'ROOM_EXPIRED'))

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
      })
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

it.each([
  { role: 'owner', playing: true },
  { role: 'member', playing: false },
] as const)('restores the saved Stream view for a $role across reloads', async ({ role, playing }) => {
  seedStoredSession({ role, playing })
  vi.mocked(api.rejoinRoom).mockResolvedValue(makeRejoinResult({ role, mode: 'stream' }))
  mountRestore()
  await waitFor(() => expect(useRoomStore.getState().state).toBe('CONNECTED'))
  expect(useListening.getState()).toMatchObject({ playing, streamMuted: role === 'owner' })
  expect(loadSessionFromStorage()?.playing).toBe(playing)
})

it('ignores a saved Playing view in Cinema', async () => {
  seedStoredSession({ playing: true })
  vi.mocked(api.rejoinRoom).mockResolvedValue(makeRejoinResult({ mode: 'cinema' }))
  mountRestore()
  await waitFor(() => expect(useRoomStore.getState().state).toBe('CONNECTED'))
  expect(useListening.getState()).toMatchObject({ playing: false, streamMuted: true })
  expect(loadSessionFromStorage()?.playing).toBeUndefined()
})

it.each(['cinema', 'stream'] as const)(
  'keeps the previous guest default in %s for sessions without a saved view',
  async (mode) => {
    seedStoredSession({ role: 'member' })
    vi.mocked(api.rejoinRoom).mockResolvedValue(makeRejoinResult({ role: 'member', mode }))
    mountRestore()
    await waitFor(() => expect(useRoomStore.getState().state).toBe('CONNECTED'))
    expect(useListening.getState().playing).toBe(mode === 'stream')
  }
)

const advance = async (ms = 0) => {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms)
  })
}

it.each([429, 500, 503, 0])('retains the session on transient status %i, then respects a revoke', async (status) => {
  vi.useFakeTimers()
  seedStoredSession({
    role: 'member',
    streamSessionId: 'old',
    whipInfo: { whip_url: 'https://example.test', whip_bearer_token: crypto.randomUUID() },
  })
  const error = status ? new ApiError('temporary', status) : new TypeError('offline')
  vi.mocked(api.rejoinRoom)
    .mockRejectedValueOnce(error)
    .mockResolvedValue(makeRejoinResult({ role: 'member' }))
  const { setLkParams } = mountRestore()
  await advance()
  await advance(999)
  expect(loadSessionFromStorage()?.streamSessionId).toBe('old')
  expect(useStreamStore.getState().whipInfo).toBeNull()
  expect(setLkParams).not.toHaveBeenCalled()
  await advance(1)
  expect(api.rejoinRoom).toHaveBeenCalledTimes(2)
  expect(useRoomStore.getState().state).toBe('CONNECTED')
  expect(loadSessionFromStorage()?.whipInfo).toBeNull()
  expect(useStreamStore.getState().whipInfo).toBeNull()
})

it.each([400, 403, 404, 410])('forgets a definitively invalid session on %i without retry', async (status) => {
  vi.useFakeTimers()
  seedStoredSession()
  vi.mocked(api.rejoinRoom).mockRejectedValue(new ApiError('ended', status))
  const { setLkParams } = mountRestore()
  await advance(60000)
  expect(api.rejoinRoom).toHaveBeenCalledTimes(1)
  expect(setLkParams).not.toHaveBeenCalled()
  expect(loadSessionFromStorage()).toBeNull()
  expect(useRoomStore.getState().recovery).toBeNull()
})

it('allows a full room to be retried manually without dropping the session', async () => {
  vi.useFakeTimers()
  seedStoredSession()
  vi.mocked(api.rejoinRoom).mockRejectedValueOnce(new ApiError('full', 409)).mockResolvedValue(makeRejoinResult())
  const { result } = mountRestore()
  await advance(60000)
  expect(result.current.recovery).toMatchObject({ full: true, step: 'manual' })
  expect(loadSessionFromStorage()).not.toBeNull()
  expect(api.rejoinRoom).toHaveBeenCalledTimes(1)
  await act(async () => {
    result.current.recovery?.retry()
    result.current.recovery?.retry()
  })
  expect(api.rejoinRoom).toHaveBeenCalledTimes(2)
  expect(useRoomStore.getState().state).toBe('CONNECTED')
})

it('cancels the timer on forget and never overwrites another tab’s new session', async () => {
  vi.useFakeTimers()
  seedStoredSession()
  vi.mocked(api.rejoinRoom).mockRejectedValue(new ApiError('limited', 429))
  const { result } = mountRestore()
  await advance()
  seedStoredSession({ participantId: 'other' })
  act(() => result.current.recovery?.forget())
  await advance(60000)
  expect(api.rejoinRoom).toHaveBeenCalledTimes(1)
  expect(loadSessionFromStorage()?.participantId).toBe('other')
  expect(useRoomStore.getState().recovery).toBeNull()
})

it('ignores a late response after another tab has marked the session as leaving', async () => {
  seedStoredSession()
  let resolve!: (value: RejoinResult) => void
  vi.mocked(api.rejoinRoom).mockReturnValue(
    new Promise((done) => {
      resolve = done
    })
  )
  const { setLkParams } = mountRestore()
  seedStoredSession({ leaving: true })
  await act(async () => resolve(makeRejoinResult()))
  expect(loadSessionFromStorage()?.leaving).toBe(true)
  expect(setLkParams).not.toHaveBeenCalled()
})

it.each(['owner', 'member'] as const)('retries only leave after a double failure for %s', async (role) => {
  vi.useFakeTimers()
  const setLkParams = vi.fn()
  const { result } = renderHook(() => {
    const session = useSessionActions(setLkParams)
    const restore = useSessionRestore(
      setLkParams,
      session.setDisplayName,
      false,
      session.reportFailure,
      session.clearError
    )
    return { ...session, ...restore }
  })
  act(() => {
    useRoomStore.getState().setRoomInfo('room-1', 'participant-1', role)
    useRoomStore.setState({ state: 'CONNECTED', liveConnected: true })
    useStreamStore.getState().setStreamStartInfo('slot', {
      whip_url: 'https://example.test',
      whip_bearer_token: crypto.randomUUID(),
    })
  })
  vi.mocked(api.stopStream).mockRejectedValue(new ApiError('unavailable', 503))
  vi.mocked(api.leaveRoom)
    .mockRejectedValueOnce(new ApiError('limited', 429))
    .mockRejectedValueOnce(new TypeError('response lost'))
    .mockResolvedValue({ left: true })
  await act(async () => {
    await result.current.leaveRoom(role === 'member')
  })
  expect(setLkParams).toHaveBeenCalledWith(null)
  expect(useRoomStore.getState().liveConnected).toBe(false)
  expect(loadSessionFromStorage()).toMatchObject({
    leaving: true,
    whipInfo: null,
    inviteToken: null,
    streamSessionId: null,
  })
  await advance(1000)
  expect(api.leaveRoom).toHaveBeenCalledTimes(2)
  await advance(1999)
  expect(loadSessionFromStorage()?.leaving).toBe(true)
  await advance(1)
  expect(api.leaveRoom).toHaveBeenCalledTimes(3)
  expect(api.stopStream).toHaveBeenCalledTimes(1)
  expect(api.rejoinRoom).not.toHaveBeenCalled()
  expect(loadSessionFromStorage()).toBeNull()
  expect(result.current.sessionError).toBe('')
})

it('resumes pending exit on reload even with an invite, then lets the user finish manually', async () => {
  vi.useFakeTimers()
  seedStoredSession({ leaving: true })
  vi.mocked(api.leaveRoom).mockResolvedValue({ left: false })
  const setLk = vi.fn(),
    setName = vi.fn()
  const { result } = renderHook(() => useSessionRestore(setLk, setName, true))
  await advance()
  await advance(1000)
  await advance(2000)
  await advance(60000)
  expect(api.leaveRoom).toHaveBeenCalledTimes(3)
  expect(result.current.recovery).toMatchObject({ leaving: true, step: 'manual' })
  expect(loadSessionFromStorage()?.leaving).toBe(true)
  vi.mocked(api.leaveRoom).mockResolvedValue({ left: true })
  await act(async () => result.current.recovery?.retry())
  expect(loadSessionFromStorage()).toBeNull()
  expect(api.rejoinRoom).not.toHaveBeenCalled()
  expect(setLk).not.toHaveBeenCalled()
})

it('does not rejoin after the saved session is forgotten in another tab during backoff', async () => {
  vi.useFakeTimers()
  seedStoredSession()
  vi.mocked(api.rejoinRoom).mockRejectedValue(new ApiError('offline', 503))
  mountRestore()
  await advance()
  localStorage.clear()
  await advance(1000)
  expect(api.rejoinRoom).toHaveBeenCalledTimes(1)
  expect(useRoomStore.getState().recovery).toBeNull()
})

it('keeps the other tab’s leave intent on a late terminal rejoin error', async () => {
  seedStoredSession()
  let reject!: (error: Error) => void
  vi.mocked(api.rejoinRoom).mockReturnValue(
    new Promise((_, fail) => {
      reject = fail
    })
  )
  mountRestore()
  seedStoredSession({ leaving: true })
  await act(async () => reject(new ApiError('expired', 410)))
  expect(loadSessionFromStorage()?.leaving).toBe(true)
  expect(useRoomStore.getState().recovery).toBeNull()
})

it('forgets a pending exit locally without any further requests', async () => {
  vi.useFakeTimers()
  seedStoredSession({ leaving: true })
  vi.mocked(api.leaveRoom).mockRejectedValue(new TypeError('offline'))
  const { result } = mountRestore()
  await advance()
  act(() => result.current.recovery?.forget())
  await advance(60000)
  expect(api.leaveRoom).toHaveBeenCalledTimes(1)
  expect(api.rejoinRoom).not.toHaveBeenCalled()
  expect(loadSessionFromStorage()).toBeNull()
  expect(result.current.isRestoringSession).toBe(false)
})
