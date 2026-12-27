import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { JoinResult, RejoinResult } from '../../types'
import { api, ApiError } from '../../services/api'
import { useChatStore } from '../../stores/chatStore'
import { loadSessionFromStorage, useRoomStore } from '../../stores/roomStore'
import { useStreamStore } from '../../stores/streamStore'
import { logger } from '../../utils/logger'
import {
  REJOIN_BACKOFF_MS,
  REJOIN_CONNECT_TIMEOUT_MS,
  REJOIN_FAILED_MESSAGE,
  REJOIN_MAX_ATTEMPTS,
  REMOVED_CLOSED_NOTICE,
  REMOVED_KICKED_NOTICE,
  REMOVED_NEUTRAL_NOTICE,
  REMOVED_UNAVAILABLE_NOTICE,
  useSessionActions,
} from '../useSessionActions'

vi.mock('../../services/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../services/api')>()
  return {
    // Keep the real ApiError class so `instanceof` checks inside the hook work.
    ApiError: actual.ApiError,
    api: {
      createRoom: vi.fn(),
      joinRoom: vi.fn(),
      rejoinRoom: vi.fn(),
      validateAdminToken: vi.fn(),
      stopStream: vi.fn(),
      leaveRoom: vi.fn(),
      closeRoom: vi.fn(),
    },
  }
})

vi.mock('../../utils/logger', () => ({
  logger: { error: vi.fn(), warn: vi.fn(), debug: vi.fn() },
}))

const roomInfo = {
  room_id: 'room-1',
  invite_token: 'invite-1',
  invite_url: 'https://example.test/join/invite-1',
  owner_session_id: 'owner-1',
  livekit_token: 'lk-token',
  livekit_url: 'ws://livekit.test',
}

const makeJoinResult = (overrides: Partial<JoinResult> = {}): JoinResult => ({
  room_id: 'room-1',
  participant_session_id: 'participant-1',
  livekit_token: 'lk-token',
  livekit_url: 'ws://livekit.test',
  role: 'member',
  muted_by_owner: false,
  ...overrides,
})

const whipInfo = { whip_url: 'https://whip.example/1', whip_bearer_token: 'token-1' }

const mountActions = () => {
  const setLkParams = vi.fn()
  const view = renderHook(() => useSessionActions(setLkParams))
  return { ...view, setLkParams }
}

const seedSession = (role: 'owner' | 'member') => {
  useRoomStore.setState({
    state: 'CONNECTED',
    roomId: 'room-1',
    participantId: 'participant-1',
    role,
    inviteToken: 'invite-1',
  })
}

const seedLiveStream = () => {
  useStreamStore.getState().setStreamStartInfo('ss-1', whipInfo)
  useStreamStore.getState().setState('LIVE')
}

beforeEach(() => {
  vi.resetAllMocks()
  localStorage.clear()
  // Landing-form prefill reads the token from the URL on mount; start every
  // test from a clean address.
  window.history.replaceState(null, '', '/')
  useRoomStore.setState({
    recovery: null,
    state: 'NOT_CONNECTED',
    roomId: null,
    participantId: null,
    inviteToken: null,
    role: null,
    reconnecting: false,
    liveConnected: false,
  })
  useStreamStore.setState({ state: 'IDLE', error: null, whipInfo: null, streamSessionId: null })
  useChatStore.getState().reset()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('useSessionActions createRoom', () => {
  it('moves CONNECTING -> CONNECTED, stores room info and LiveKit params', async () => {
    let stateWhileCallingApi = ''
    vi.mocked(api.createRoom).mockImplementation(async () => {
      stateWhileCallingApi = useRoomStore.getState().state
      return roomInfo
    })

    const { result, setLkParams } = mountActions()
    act(() => {
      result.current.setDisplayName('Alice')
      result.current.setAdminToken('admin-secret')
    })
    await act(async () => {
      await result.current.createRoom()
    })

    expect(api.createRoom).toHaveBeenCalledWith('Alice', 'admin-secret')
    expect(stateWhileCallingApi).toBe('CONNECTING')
    expect(useRoomStore.getState()).toMatchObject({
      state: 'CONNECTED',
      roomId: 'room-1',
      participantId: 'owner-1',
      role: 'owner',
      inviteToken: 'invite-1',
    })
    expect(setLkParams).toHaveBeenCalledWith({
      url: 'ws://livekit.test',
      token: 'lk-token',
      room_id: 'room-1',
    })
    expect(result.current.sessionError).toBe('')
  })

  it('moves to NOT_CONNECTED and surfaces the error when create fails', async () => {
    vi.mocked(api.createRoom).mockRejectedValue(new Error('Create room failed: Invalid admin token'))

    const { result } = mountActions()
    act(() => {
      result.current.setDisplayName('Alice')
      result.current.setAdminToken('wrong-secret')
    })
    await act(async () => {
      await result.current.createRoom()
    })

    expect(useRoomStore.getState().state).toBe('NOT_CONNECTED')
    expect(useRoomStore.getState().roomId).toBeNull()
    expect(result.current.sessionError).toBe('Create room failed: Invalid admin token')
    expect(logger.error).toHaveBeenCalledWith('Create room failed:', expect.any(Error))
  })

  it('uses a generic error message for non-Error rejections', async () => {
    vi.mocked(api.createRoom).mockRejectedValue('boom')

    const { result } = mountActions()
    act(() => {
      result.current.setDisplayName('Alice')
      result.current.setAdminToken('admin-secret')
    })
    await act(async () => {
      await result.current.createRoom()
    })

    expect(result.current.sessionError).toBe('Something went wrong')
  })

  it('does nothing when the display name or admin token is missing', async () => {
    const { result } = mountActions()
    act(() => {
      result.current.setDisplayName('   ')
    })
    await act(async () => {
      await result.current.createRoom()
    })

    expect(api.createRoom).not.toHaveBeenCalled()
    expect(useRoomStore.getState().state).toBe('NOT_CONNECTED')
  })
})

describe('useSessionActions joinRoom', () => {
  it('moves CONNECTING -> CONNECTED and waits for media when the slot is starting', async () => {
    let stateWhileCallingApi = ''
    vi.mocked(api.joinRoom).mockImplementation(async () => {
      stateWhileCallingApi = useRoomStore.getState().state
      return makeJoinResult({ active_stream: { stream_session_id: 'ss-1', state: 'starting' } })
    })

    const { result, setLkParams } = mountActions()
    act(() => {
      result.current.setDisplayName('Bob')
      result.current.setInviteToken('invite-1')
    })
    await act(async () => {
      await result.current.joinRoom()
    })

    expect(api.joinRoom).toHaveBeenCalledWith('invite-1', 'Bob')
    expect(stateWhileCallingApi).toBe('CONNECTING')
    expect(useRoomStore.getState()).toMatchObject({
      state: 'CONNECTED',
      roomId: 'room-1',
      participantId: 'participant-1',
      role: 'member',
    })
    expect(useStreamStore.getState().state).toBe('AWAITING_STREAM')
    expect(useStreamStore.getState().streamSessionId).toBe('ss-1')
    expect(setLkParams).toHaveBeenCalledWith({
      url: 'ws://livekit.test',
      token: 'lk-token',
      room_id: 'room-1',
    })
  })

  it('keeps IDLE when the room has no active stream', async () => {
    vi.mocked(api.joinRoom).mockResolvedValue(makeJoinResult())

    const { result } = mountActions()
    act(() => {
      result.current.setDisplayName('Bob')
      result.current.setInviteToken('invite-1')
    })
    await act(async () => {
      await result.current.joinRoom()
    })

    expect(useStreamStore.getState().state).toBe('IDLE')
    expect(useStreamStore.getState().streamSessionId).toBeNull()
  })

  it('maps a non-live active stream to IDLE and frees the local slot', async () => {
    vi.mocked(api.joinRoom).mockResolvedValue(
      makeJoinResult({ active_stream: { stream_session_id: 'ss-2', state: 'ended' } }),
    )

    const { result } = mountActions()
    act(() => {
      result.current.setDisplayName('Bob')
      result.current.setInviteToken('invite-1')
    })
    await act(async () => {
      await result.current.joinRoom()
    })

    expect(useStreamStore.getState().state).toBe('IDLE')
    expect(useStreamStore.getState().streamSessionId).toBeNull()
  })

  it('moves to NOT_CONNECTED and stores sessionError when join fails', async () => {
    vi.mocked(api.joinRoom).mockRejectedValue(new Error('Join room failed: Room is full'))

    const { result } = mountActions()
    act(() => {
      result.current.setDisplayName('Bob')
      result.current.setInviteToken('invite-1')
    })
    await act(async () => {
      await result.current.joinRoom()
    })

    expect(useRoomStore.getState().state).toBe('NOT_CONNECTED')
    expect(useRoomStore.getState().roomId).toBeNull()
    expect(result.current.sessionError).toBe('Join room failed: Room is full')
  })

  it('does nothing when the display name or invite token is missing', async () => {
    const { result } = mountActions()
    act(() => {
      result.current.setInviteToken('invite-1')
    })
    await act(async () => {
      await result.current.joinRoom()
    })

    expect(api.joinRoom).not.toHaveBeenCalled()
  })
})

describe('useSessionActions unlockAdmin', () => {
  it('unlocks admin with a valid token', async () => {
    vi.mocked(api.validateAdminToken).mockResolvedValue({ valid: true })

    const { result } = mountActions()
    act(() => {
      result.current.setAdminToken('admin-secret')
    })
    await act(async () => {
      await result.current.unlockAdmin()
    })

    expect(api.validateAdminToken).toHaveBeenCalledWith('admin-secret')
    expect(result.current.adminUnlocked).toBe(true)
    expect(result.current.adminError).toBe('')
  })

  it('reports an invalid token and clears the error when typing again', async () => {
    vi.mocked(api.validateAdminToken).mockResolvedValue({ valid: false })

    const { result } = mountActions()
    act(() => {
      result.current.setAdminToken('wrong')
    })
    await act(async () => {
      await result.current.unlockAdmin()
    })

    expect(result.current.adminUnlocked).toBe(false)
    expect(result.current.adminError).toBe('Invalid admin token')

    act(() => {
      result.current.setAdminToken('wrong-again')
    })
    expect(result.current.adminError).toBe('')
  })

  it('reports validation failures', async () => {
    vi.mocked(api.validateAdminToken).mockRejectedValue(new Error('network down'))

    const { result } = mountActions()
    act(() => {
      result.current.setAdminToken('admin-secret')
    })
    await act(async () => {
      await result.current.unlockAdmin()
    })

    expect(result.current.adminUnlocked).toBe(false)
    expect(result.current.adminError).toBe('Validation failed')
    expect(logger.error).toHaveBeenCalledWith('Validate admin token failed:', expect.any(Error))
  })
})

describe('useSessionActions leaveRoom', () => {
  it('stops the active stream before leaving for the owner and resets the stores', async () => {
    seedSession('owner')
    seedLiveStream()
    useChatStore.getState().addMessage({
      message_id: 'm-1',
      author_id: 'participant-1',
      client_message_id: 'c-1',
      text: 'hello',
      created_at: '2026-01-01T00:00:00Z',
    })

    let stateWhileStopping = ''
    vi.mocked(api.stopStream).mockImplementation(async () => {
      stateWhileStopping = useStreamStore.getState().state
      return { stopped: true }
    })
    vi.mocked(api.leaveRoom).mockResolvedValue({ left: true })

    const { result, setLkParams } = mountActions()
    await act(async () => {
      await result.current.leaveRoom()
    })

    expect(stateWhileStopping).toBe('STOPPING')
    expect(api.stopStream).toHaveBeenCalledWith('room-1', 'participant-1', 'ss-1')
    expect(api.leaveRoom).toHaveBeenCalledWith('room-1', 'participant-1')
    expect(vi.mocked(api.stopStream).mock.invocationCallOrder[0]).toBeLessThan(
      vi.mocked(api.leaveRoom).mock.invocationCallOrder[0],
    )
    expect(setLkParams).toHaveBeenCalledWith(null)
    expect(useRoomStore.getState()).toMatchObject({
      state: 'NOT_CONNECTED',
      roomId: null,
      participantId: null,
      role: null,
    })
    expect(useStreamStore.getState()).toMatchObject({
      state: 'IDLE',
      streamSessionId: null,
      whipInfo: null,
    })
    expect(useChatStore.getState().messages).toEqual([])
  })

  it('stops a verified delegate’s own source even when the subsequent leave is rate limited', async () => {
    seedSession('member')
    seedLiveStream()
    vi.mocked(api.stopStream).mockResolvedValue({ stopped: true })
    vi.mocked(api.leaveRoom).mockRejectedValue(new ApiError('Limited', 429))
    const { result } = mountActions()
    await act(async () => { await result.current.leaveRoom(true) })
    expect(api.stopStream).toHaveBeenCalledWith('room-1', 'participant-1', 'ss-1')
    expect(api.stopStream).toHaveBeenCalledBefore(vi.mocked(api.leaveRoom))
    expect(result.current.sessionError).toBe('Leave failed')
  })

  it('does not call stopStream when a viewer leaves a room with an active stream', async () => {
    seedSession('member')
    seedLiveStream()
    vi.mocked(api.leaveRoom).mockResolvedValue({ left: true })

    const { result } = mountActions()
    await act(async () => {
      await result.current.leaveRoom()
    })

    expect(api.stopStream).not.toHaveBeenCalled()
    expect(api.leaveRoom).toHaveBeenCalledWith('room-1', 'participant-1')
    expect(useStreamStore.getState().state).toBe('IDLE')
    expect(useRoomStore.getState().state).toBe('NOT_CONNECTED')
  })

  it('does not call stopStream when the owner leaves without an active stream', async () => {
    seedSession('owner')
    vi.mocked(api.leaveRoom).mockResolvedValue({ left: true })

    const { result } = mountActions()
    await act(async () => {
      await result.current.leaveRoom()
    })

    expect(api.stopStream).not.toHaveBeenCalled()
    expect(api.leaveRoom).toHaveBeenCalledWith('room-1', 'participant-1')
  })

  it('still leaves and resets when stopping the stream fails', async () => {
    seedSession('owner')
    seedLiveStream()
    vi.mocked(api.stopStream).mockRejectedValue(new Error('Stop stream failed: forbidden'))
    vi.mocked(api.leaveRoom).mockResolvedValue({ left: true })

    const { result } = mountActions()
    await act(async () => {
      await result.current.leaveRoom()
    })

    expect(logger.error).toHaveBeenCalledWith('Stop stream on leave failed:', expect.any(Error))
    expect(api.leaveRoom).toHaveBeenCalledWith('room-1', 'participant-1')
    expect(useRoomStore.getState().state).toBe('NOT_CONNECTED')
  })

  it('resets local state when leaving the room fails', async () => {
    seedSession('member')
    vi.mocked(api.leaveRoom).mockRejectedValue(new Error('Leave room failed: network'))

    const { result } = mountActions()
    await act(async () => {
      await result.current.leaveRoom()
    })

    expect(logger.error).toHaveBeenCalledWith('Leave room failed:', expect.any(Error))
    expect(useRoomStore.getState().state).toBe('NOT_CONNECTED')
    expect(useRoomStore.getState().roomId).toBeNull()
  })

  it('does not call the API when there is no active session', async () => {
    const { result, setLkParams } = mountActions()
    await act(async () => {
      await result.current.leaveRoom()
    })

    expect(api.leaveRoom).not.toHaveBeenCalled()
    expect(setLkParams).toHaveBeenCalledWith(null)
  })
})

describe('useSessionActions copyInvite', () => {
  const stubClipboard = (value: unknown) => {
    Object.defineProperty(navigator, 'clipboard', { value, configurable: true })
  }

  it('copies the stored invite token and resets the copied flag after 2 seconds', async () => {
    useRoomStore.setState({ inviteToken: 'invite-1' })
    const writeText = vi.fn().mockResolvedValue(undefined)
    stubClipboard({ writeText })

    vi.useFakeTimers()
    const { result } = mountActions()
    await act(async () => {
      await result.current.copyInvite()
    })

    expect(writeText).toHaveBeenCalledWith('invite-1')
    expect(result.current.copied).toBe(true)

    act(() => {
      vi.advanceTimersByTime(2000)
    })
    expect(result.current.copied).toBe(false)
  })

  it('does nothing when there is no invite token', async () => {
    const writeText = vi.fn()
    stubClipboard({ writeText })

    const { result } = mountActions()
    await act(async () => {
      await result.current.copyInvite()
    })

    expect(writeText).not.toHaveBeenCalled()
    expect(result.current.copied).toBe(false)
  })

  it('logs a warning and stays uncopied when the clipboard write rejects', async () => {
    useRoomStore.setState({ inviteToken: 'invite-1' })
    stubClipboard({ writeText: vi.fn().mockRejectedValue(new Error('denied')) })

    const { result } = mountActions()
    await act(async () => {
      await result.current.copyInvite()
    })

    expect(result.current.copied).toBe(false)
    expect(logger.warn).toHaveBeenCalledWith('Copy invite failed:', expect.any(Error))
  })

  it('logs a warning when the Clipboard API is unavailable', async () => {
    useRoomStore.setState({ inviteToken: 'invite-1' })
    stubClipboard(undefined)

    const { result } = mountActions()
    await act(async () => {
      await result.current.copyInvite()
    })

    expect(result.current.copied).toBe(false)
    expect(logger.warn).toHaveBeenCalledWith('Copy invite failed:', expect.any(Error))
  })
})

describe('useSessionActions closeRoom', () => {
  it('asks the server to close the room without touching the stores', async () => {
    seedSession('owner')
    seedLiveStream()
    useChatStore.getState().addMessage({
      message_id: 'm-1',
      author_id: 'participant-1',
      client_message_id: 'c-1',
      text: 'hello',
      created_at: '2026-01-01T00:00:00Z',
    })
    vi.mocked(api.closeRoom).mockResolvedValue({ closed: true })

    const { result, setLkParams } = mountActions()
    await act(async () => {
      await result.current.closeRoom()
    })

    expect(api.closeRoom).toHaveBeenCalledWith('room-1', 'participant-1')
    // The server removes every participant (owner included) via LiveKit; the
    // local reset happens in handleRemoved when LiveKit disconnects us, so a
    // successful close must not reset anything by itself.
    expect(api.stopStream).not.toHaveBeenCalled()
    expect(api.leaveRoom).not.toHaveBeenCalled()
    expect(setLkParams).not.toHaveBeenCalled()
    expect(useRoomStore.getState().state).toBe('CONNECTED')
    expect(useStreamStore.getState().state).toBe('LIVE')
    expect(useChatStore.getState().messages).toHaveLength(1)
  })

  it('surfaces the failure as a session error without resetting the session', async () => {
    seedSession('owner')
    vi.mocked(api.closeRoom).mockRejectedValue(new Error('Close room failed: Only room owner can close the room'))

    const { result } = mountActions()
    await act(async () => {
      await result.current.closeRoom()
    })

    expect(logger.error).toHaveBeenCalledWith('Close room failed:', expect.any(Error))
    expect(result.current.sessionError).toBe('Close room failed: Only room owner can close the room')
    expect(useRoomStore.getState().state).toBe('CONNECTED')
  })

  it('does not call the API without an active session', async () => {
    const { result } = mountActions()
    await act(async () => {
      await result.current.closeRoom()
    })

    expect(api.closeRoom).not.toHaveBeenCalled()
  })
})

describe('useSessionActions handleRemoved', () => {
  it('resets every store and the LiveKit params without destructive server calls', async () => {
    seedSession('member')
    seedLiveStream()
    useChatStore.getState().addMessage({
      message_id: 'm-1',
      author_id: 'participant-1',
      client_message_id: 'c-1',
      text: 'hello',
      created_at: '2026-01-01T00:00:00Z',
    })

    const { result, setLkParams } = mountActions()
    await act(async () => {
      await result.current.handleRemoved()
    })

    // Purely client-side reset: the server already marked the session left.
    // The only server call is the one-shot diagnostic rejoin that classifies
    // the removal for the landing notice; no leave/stopStream is replayed.
    expect(api.leaveRoom).not.toHaveBeenCalled()
    expect(api.stopStream).not.toHaveBeenCalled()
    expect(api.rejoinRoom).toHaveBeenCalledWith('participant-1')
    expect(setLkParams).toHaveBeenCalledWith(null)
    expect(useRoomStore.getState()).toMatchObject({
      state: 'NOT_CONNECTED',
      roomId: null,
      participantId: null,
      role: null,
    })
    expect(useStreamStore.getState()).toMatchObject({
      state: 'IDLE',
      streamSessionId: null,
      whipInfo: null,
    })
    expect(useChatStore.getState().messages).toEqual([])
  })

  it('shows the neutral notice when the diagnostic rejoin still succeeds', async () => {
    seedSession('member')

    const { result } = mountActions()
    await act(async () => {
      await result.current.handleRemoved()
    })

    expect(result.current.notice).toBe(REMOVED_NEUTRAL_NOTICE)
    expect(result.current.sessionError).toBe('')
  })

  it('refines the notice to the kick message on a PARTICIPANT_KICKED probe answer', async () => {
    seedSession('member')
    vi.mocked(api.rejoinRoom).mockRejectedValue(
      new ApiError('Rejoin room failed: participant was kicked from the room', 403, 'PARTICIPANT_KICKED'),
    )

    const { result } = mountActions()
    await act(async () => {
      await result.current.handleRemoved()
    })

    expect(api.rejoinRoom).toHaveBeenCalledTimes(1)
    expect(result.current.notice).toBe(REMOVED_KICKED_NOTICE)
    expect(result.current.sessionError).toBe('')
  })

  it('refines the notice to the room-closed message on a ROOM_UNAVAILABLE probe answer', async () => {
    seedSession('member')
    vi.mocked(api.rejoinRoom).mockRejectedValue(
      new ApiError('Rejoin room failed: room is no longer available', 410, 'ROOM_UNAVAILABLE'),
    )

    const { result } = mountActions()
    await act(async () => {
      await result.current.handleRemoved()
    })

    expect(result.current.notice).toBe(REMOVED_CLOSED_NOTICE)
    expect(result.current.sessionError).toBe('')
  })

  it.each([
    [410, 'ROOM_EXPIRED'],
    [404, 'ROOM_NOT_FOUND'],
    [404, 'PARTICIPANT_NOT_FOUND'],
  ])('shows the room-unavailable notice on a terminal %i %s probe answer', async (status, code) => {
    seedSession('member')
    vi.mocked(api.rejoinRoom).mockRejectedValue(
      new ApiError(`Rejoin room failed: session is over (${code})`, status, code),
    )

    const { result } = mountActions()
    await act(async () => {
      await result.current.handleRemoved()
    })

    expect(result.current.notice).toBe(REMOVED_UNAVAILABLE_NOTICE)
    expect(result.current.sessionError).toBe('')
  })

  it('keeps the neutral notice when the diagnostic rejoin fails on the transport', async () => {
    seedSession('member')
    vi.mocked(api.rejoinRoom).mockRejectedValue(new TypeError('Failed to fetch'))

    const { result } = mountActions()
    await act(async () => {
      await result.current.handleRemoved()
    })

    expect(result.current.notice).toBe(REMOVED_NEUTRAL_NOTICE)
    expect(result.current.sessionError).toBe('')
  })

  it('does not refine the notice when the user already re-joined before the probe resolves', async () => {
    seedSession('member')
    let rejectProbe!: (err: unknown) => void
    vi.mocked(api.rejoinRoom).mockImplementation(
      () => new Promise((_resolve, reject) => {
        rejectProbe = reject
      }),
    )

    const { result } = mountActions()
    let removed!: Promise<void>
    act(() => {
      removed = result.current.handleRemoved()
    })

    // The user re-joins a room while the probe is still in flight.
    act(() => {
      useRoomStore.setState({ state: 'CONNECTED', roomId: 'room-2', participantId: 'participant-2' })
    })
    await act(async () => {
      rejectProbe(new ApiError('Rejoin room failed: participant was kicked from the room', 403, 'PARTICIPANT_KICKED'))
      await removed
    })

    // The stale probe must not overwrite the new session's screen with the
    // kick notice.
    expect(result.current.notice).toBe(REMOVED_NEUTRAL_NOTICE)
    expect(result.current.sessionError).toBe('')
  })
})

describe('useSessionActions invite link', () => {
  const stubClipboard = (value: unknown) => {
    Object.defineProperty(navigator, 'clipboard', { value, configurable: true })
  }

  it('prefills the invite token and opens the join section from ?token=', () => {
    window.history.replaceState(null, '', '/?token=invite-from-link')

    const { result } = mountActions()

    expect(result.current.inviteToken).toBe('invite-from-link')
    expect(result.current.showJoin).toBe(true)
    // The token is stripped from the address bar after being read.
    expect(window.location.pathname).toBe('/')
    expect(window.location.search).toBe('')
  })

  it('prefills from a #token= fragment as well', () => {
    window.history.replaceState(null, '', '/#token=invite-from-hash')

    const { result } = mountActions()

    expect(result.current.inviteToken).toBe('invite-from-hash')
    expect(result.current.showJoin).toBe(true)
    expect(window.location.hash).toBe('')
  })

  it('prefers the ?token= parameter over the #token= fragment', () => {
    window.history.replaceState(null, '', '/?token=from-search#token=from-hash')

    const { result } = mountActions()

    expect(result.current.inviteToken).toBe('from-search')
    expect(window.location.search).toBe('')
    expect(window.location.hash).toBe('')
  })

  it('leaves the landing form untouched when the URL carries no token', () => {
    const { result } = mountActions()

    expect(result.current.inviteToken).toBe('')
    expect(result.current.showJoin).toBe(false)
  })

  it('keeps manual input working after a link prefill', () => {
    window.history.replaceState(null, '', '/?token=from-link')

    const { result } = mountActions()
    expect(result.current.inviteToken).toBe('from-link')

    act(() => {
      result.current.setInviteToken('manual-token')
      result.current.setShowJoin(true)
    })

    expect(result.current.inviteToken).toBe('manual-token')
    expect(result.current.showJoin).toBe(true)
  })

  it('copies a shareable invite link with the token URL-encoded', async () => {
    useRoomStore.setState({ inviteToken: 'invite+1=' })
    const writeText = vi.fn().mockResolvedValue(undefined)
    stubClipboard({ writeText })

    vi.useFakeTimers()
    const { result } = mountActions()
    await act(async () => {
      await result.current.copyInviteLink()
    })

    const expected = `${window.location.origin}${window.location.pathname}?token=invite%2B1%3D`
    expect(writeText).toHaveBeenCalledWith(expected)
    expect(result.current.copiedLink).toBe(true)

    act(() => {
      vi.advanceTimersByTime(2000)
    })
    expect(result.current.copiedLink).toBe(false)
  })

  it('does nothing when there is no invite token to link to', async () => {
    const writeText = vi.fn()
    stubClipboard({ writeText })

    const { result } = mountActions()
    await act(async () => {
      await result.current.copyInviteLink()
    })

    expect(writeText).not.toHaveBeenCalled()
    expect(result.current.copiedLink).toBe(false)
  })

  it('logs a warning and stays uncopied when the clipboard write rejects', async () => {
    useRoomStore.setState({ inviteToken: 'invite-1' })
    stubClipboard({ writeText: vi.fn().mockRejectedValue(new Error('denied')) })

    const { result } = mountActions()
    await act(async () => {
      await result.current.copyInviteLink()
    })

    expect(result.current.copiedLink).toBe(false)
    expect(logger.warn).toHaveBeenCalledWith('Copy invite link failed:', expect.any(Error))
  })
})

describe('useSessionActions autoRejoin', () => {
  const makeRejoinResult = (overrides: Partial<RejoinResult> = {}): RejoinResult => ({
    room_id: 'room-1',
    participant_session_id: 'participant-1',
    livekit_token: 'lk-token-fresh',
    livekit_url: 'ws://livekit.test',
    role: 'member',
    display_name: 'Alice',
    muted_by_owner: false,
    ...overrides,
  })

  it('restores the connection with fresh LiveKit params from /rooms/rejoin', async () => {
    seedSession('member')
    vi.mocked(api.rejoinRoom).mockResolvedValue(makeRejoinResult())

    const { result, setLkParams } = mountActions()
    let promise!: Promise<void>
    act(() => {
      promise = result.current.handleAutoRejoin()
    })
    await act(async () => {
      await Promise.resolve()
    })

    expect(api.rejoinRoom).toHaveBeenCalledWith('participant-1')
    expect(setLkParams).toHaveBeenCalledWith({
      url: 'ws://livekit.test',
      token: 'lk-token-fresh',
      room_id: 'room-1',
    })
    expect(useRoomStore.getState().state).toBe('CONNECTED')

    // The loop returns only once the transport is actually up: simulate the
    // useLiveKitRoom success sequence (room.connect resolved).
    act(() => {
      useRoomStore.setState({ liveConnected: true, reconnecting: false })
    })
    await act(async () => {
      await promise
    })

    expect(useRoomStore.getState().state).toBe('CONNECTED')
    expect(useRoomStore.getState().reconnecting).toBe(false)
  })

  it('adopts the active stream reported by the rejoin response', async () => {
    seedSession('owner')
    vi.mocked(api.rejoinRoom).mockResolvedValue(
      makeRejoinResult({
        role: 'owner',
        active_stream: { stream_session_id: 'ss-9', state: 'active' },
      }),
    )

    const { result } = mountActions()
    let promise!: Promise<void>
    act(() => {
      promise = result.current.handleAutoRejoin()
    })
    await act(async () => {
      await Promise.resolve()
    })
    act(() => {
      useRoomStore.setState({ liveConnected: true, reconnecting: false })
    })
    await act(async () => {
      await promise
    })

    expect(useStreamStore.getState()).toMatchObject({ state: 'AWAITING_STREAM', streamSessionId: 'ss-9' })
  })

  it('maps a non-live active stream to IDLE', async () => {
    seedSession('member')
    vi.mocked(api.rejoinRoom).mockResolvedValue(
      makeRejoinResult({ active_stream: { stream_session_id: 'ss-9', state: 'ended' } }),
    )

    const { result } = mountActions()
    let promise!: Promise<void>
    act(() => {
      promise = result.current.handleAutoRejoin()
    })
    await act(async () => {
      await Promise.resolve()
    })
    act(() => {
      useRoomStore.setState({ liveConnected: true, reconnecting: false })
    })
    await act(async () => {
      await promise
    })

    expect(useStreamStore.getState()).toMatchObject({ state: 'IDLE', streamSessionId: null })
  })

  it('does nothing when there is no participant session to rejoin', async () => {
    const { result } = mountActions()
    await act(async () => {
      await result.current.handleAutoRejoin()
    })

    expect(api.rejoinRoom).not.toHaveBeenCalled()
  })

  it('retries transient failures with backoff and restores the connection on a later attempt', async () => {
    seedSession('member')
    vi.useFakeTimers()
    vi.mocked(api.rejoinRoom)
      .mockRejectedValueOnce(new ApiError('Rejoin room failed: internal error', 500))
      .mockRejectedValueOnce(new ApiError('Rejoin room failed: internal error', 502))
      .mockResolvedValueOnce(makeRejoinResult())

    const { result, setLkParams } = mountActions()
    let promise!: Promise<void>
    act(() => {
      promise = result.current.handleAutoRejoin()
    })
    await act(async () => {
      await Promise.resolve()
    })
    expect(api.rejoinRoom).toHaveBeenCalledTimes(1)

    await act(async () => {
      await vi.advanceTimersByTimeAsync(REJOIN_BACKOFF_MS[0])
    })
    expect(api.rejoinRoom).toHaveBeenCalledTimes(2)

    await act(async () => {
      await vi.advanceTimersByTimeAsync(REJOIN_BACKOFF_MS[1])
    })
    act(() => {
      useRoomStore.setState({ liveConnected: true, reconnecting: false })
    })
    await act(async () => {
      await promise
    })

    expect(api.rejoinRoom).toHaveBeenCalledTimes(3)
    expect(setLkParams).toHaveBeenCalledWith({
      url: 'ws://livekit.test',
      token: 'lk-token-fresh',
      room_id: 'room-1',
    })
    expect(useRoomStore.getState().state).toBe('CONNECTED')
    expect(result.current.sessionError).toBe('')
  })

  it.each([
    [410, 'ROOM_UNAVAILABLE'],
    [410, 'ROOM_EXPIRED'],
    [404, 'ROOM_NOT_FOUND'],
    [404, 'PARTICIPANT_NOT_FOUND'],
    [409, 'ROOM_FULL'],
    [403, 'PARTICIPANT_KICKED'],
  ])('stops the live retry loop on %i %s', async (status, code) => {
    seedSession('member')
    seedLiveStream()
    useChatStore.getState().addMessage({
      message_id: 'm-1',
      author_id: 'participant-1',
      client_message_id: 'c-1',
      text: 'hello',
      created_at: '2026-01-01T00:00:00Z',
    })
    vi.useFakeTimers()
    vi.mocked(api.rejoinRoom).mockRejectedValue(
      new ApiError(`Rejoin room failed: session is over (${code})`, status, code),
    )

    const { result, setLkParams } = mountActions()
    await act(async () => {
      await result.current.handleAutoRejoin()
    })

    expect(api.rejoinRoom).toHaveBeenCalledTimes(1)
    expect(setLkParams).toHaveBeenCalledWith(null)
    expect(useRoomStore.getState()).toMatchObject({
      state: 'NOT_CONNECTED',
      roomId: null,
      participantId: null,
      role: null,
      reconnecting: false,
    })
    expect(useStreamStore.getState()).toMatchObject({ state: 'IDLE', streamSessionId: null, whipInfo: null })
    expect(useChatStore.getState().messages).toEqual([])
    expect(result.current.sessionError).toBe(`Rejoin room failed: session is over (${code})`)
    expect(result.current.notice).toBe('')

    expect(useRoomStore.getState().recovery?.full).toBe(status === 409 ? true : undefined)
    // No retry ever fires, even after the whole backoff window.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60000)
    })
    expect(api.rejoinRoom).toHaveBeenCalledTimes(1)
  })

  it('preserves session after REJOIN_MAX_ATTEMPTS retryable failures for manual recovery', async () => {
    seedSession('member')
    useRoomStore.getState().setRoomInfo('room-1', 'participant-1', 'member')
    seedLiveStream()
    vi.useFakeTimers()
    vi.mocked(api.rejoinRoom).mockRejectedValue(new ApiError('Rejoin room failed: internal error', 500))

    const { result, setLkParams } = mountActions()
    let promise!: Promise<void>
    act(() => {
      promise = result.current.handleAutoRejoin()
    })
    for (let i = 0; i < REJOIN_MAX_ATTEMPTS - 1; i++) {
      await act(async () => {
        await vi.advanceTimersByTimeAsync(REJOIN_BACKOFF_MS[i])
      })
    }
    await act(async () => {
      await promise
    })

    expect(api.rejoinRoom).toHaveBeenCalledTimes(REJOIN_MAX_ATTEMPTS)
    expect(setLkParams).toHaveBeenCalledWith(null)
    expect(useRoomStore.getState().state).toBe('NOT_CONNECTED')
    expect(result.current.sessionError).toBe(REJOIN_FAILED_MESSAGE)
    expect(useRoomStore.getState().recovery?.step).toBe('manual')
    expect(useStreamStore.getState().whipInfo).toBeNull()
    expect(loadSessionFromStorage()?.streamSessionId).toBe('ss-1')

    await act(async () => {
      await vi.advanceTimersByTimeAsync(60000)
    })
    expect(api.rejoinRoom).toHaveBeenCalledTimes(REJOIN_MAX_ATTEMPTS)
  })

  it('retries the whole rejoin+connect cycle when LiveKit connect keeps failing after a successful rejoin', async () => {
    seedSession('member')
    vi.useFakeTimers()
    vi.mocked(api.rejoinRoom).mockResolvedValue(makeRejoinResult())

    const { result, setLkParams } = mountActions()
    let promise!: Promise<void>
    act(() => {
      promise = result.current.handleAutoRejoin()
    })

    // Attempt 1: the rejoin API succeeds, but the LiveKit connect never
    // resolves — the connect timeout must burn the attempt instead of
    // leaving the UI in an optimistic CONNECTED.
    await act(async () => {
      await Promise.resolve()
    })
    expect(api.rejoinRoom).toHaveBeenCalledTimes(1)
    expect(setLkParams).toHaveBeenCalledTimes(1)
    expect(useRoomStore.getState().state).toBe('CONNECTED')

    await act(async () => {
      await vi.advanceTimersByTimeAsync(REJOIN_CONNECT_TIMEOUT_MS)
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(REJOIN_BACKOFF_MS[0])
    })
    expect(api.rejoinRoom).toHaveBeenCalledTimes(2)

    await act(async () => {
      await vi.advanceTimersByTimeAsync(REJOIN_CONNECT_TIMEOUT_MS)
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(REJOIN_BACKOFF_MS[1])
    })
    expect(api.rejoinRoom).toHaveBeenCalledTimes(3)

    await act(async () => {
      await vi.advanceTimersByTimeAsync(REJOIN_CONNECT_TIMEOUT_MS)
    })
    await act(async () => {
      await promise
    })

    // Exhausted attempts reset to the landing screen.
    expect(api.rejoinRoom).toHaveBeenCalledTimes(REJOIN_MAX_ATTEMPTS)
    expect(setLkParams).toHaveBeenLastCalledWith(null)
    expect(useRoomStore.getState()).toMatchObject({
      state: 'NOT_CONNECTED',
      roomId: null,
      reconnecting: false,
    })
    expect(result.current.sessionError).toBe(REJOIN_FAILED_MESSAGE)
  })

  it('recovers when the LiveKit connect succeeds on a later rejoin attempt', async () => {
    seedSession('member')
    vi.useFakeTimers()
    vi.mocked(api.rejoinRoom).mockResolvedValue(makeRejoinResult())

    const { result, setLkParams } = mountActions()
    let promise!: Promise<void>
    act(() => {
      promise = result.current.handleAutoRejoin()
    })
    await act(async () => {
      await Promise.resolve()
    })
    expect(api.rejoinRoom).toHaveBeenCalledTimes(1)

    // Attempt 1 times out on the connect, attempt 2 gets a working LiveKit.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(REJOIN_CONNECT_TIMEOUT_MS + REJOIN_BACKOFF_MS[0])
    })
    expect(api.rejoinRoom).toHaveBeenCalledTimes(2)
    expect(setLkParams).toHaveBeenCalledTimes(2)

    act(() => {
      useRoomStore.setState({ liveConnected: true, reconnecting: false })
    })
    await act(async () => {
      await promise
    })

    expect(setLkParams).not.toHaveBeenCalledWith(null)
    expect(useRoomStore.getState()).toMatchObject({
      state: 'CONNECTED',
      roomId: 'room-1',
      reconnecting: false,
    })
    expect(result.current.sessionError).toBe('')
  })

  it('treats a transport failure (no HTTP status) as retryable', async () => {
    seedSession('member')
    vi.useFakeTimers()
    vi.mocked(api.rejoinRoom)
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce(makeRejoinResult())

    const { result, setLkParams } = mountActions()
    let promise!: Promise<void>
    act(() => {
      promise = result.current.handleAutoRejoin()
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(REJOIN_BACKOFF_MS[0])
    })
    act(() => {
      useRoomStore.setState({ liveConnected: true, reconnecting: false })
    })
    await act(async () => {
      await promise
    })

    expect(api.rejoinRoom).toHaveBeenCalledTimes(2)
    expect(setLkParams).toHaveBeenCalledWith({
      url: 'ws://livekit.test',
      token: 'lk-token-fresh',
      room_id: 'room-1',
    })
  })

  it('cancels a pending retry when the user leaves explicitly', async () => {
    seedSession('member')
    vi.useFakeTimers()
    vi.mocked(api.rejoinRoom).mockRejectedValue(new ApiError('Rejoin room failed: internal error', 500))
    vi.mocked(api.leaveRoom).mockResolvedValue({ left: true })

    const { result } = mountActions()
    let promise!: Promise<void>
    act(() => {
      promise = result.current.handleAutoRejoin()
    })
    await act(async () => {
      await Promise.resolve()
    })
    await act(async () => {
      await result.current.leaveRoom()
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60000)
    })
    await act(async () => {
      await promise
    })

    expect(api.rejoinRoom).toHaveBeenCalledTimes(1)
    expect(useRoomStore.getState().state).toBe('NOT_CONNECTED')
    expect(result.current.sessionError).toBe('')
  })
})

it('clears the creation secret on success and cancellation', async () => {
  const { result } = mountActions()
  vi.mocked(api.createRoom).mockResolvedValue(roomInfo)
  act(() => result.current.setAdminToken(crypto.randomUUID()))
  act(() => result.current.cancel())
  expect(result.current.adminToken).toBe('')
  act(() => {
    result.current.setDisplayName('Alice')
    result.current.setAdminToken(crypto.randomUUID())
  })
  await act(async () => { await result.current.createRoom({ name: 'Test', mode: 'cinema' }) })
  expect(result.current.adminToken).toBe('')
  expect(result.current.adminUnlocked).toBe(false)
})

it('allows just one in-flight join and remembers a name only on consent', async () => {
  const { result } = mountActions()
  vi.mocked(api.joinRoom).mockResolvedValue(makeJoinResult())
  act(() => {
    result.current.setDisplayName('Alice')
    result.current.setInviteToken(crypto.randomUUID())
  })
  await act(async () => { await Promise.all([result.current.joinRoom(false, true), result.current.joinRoom(false, true)]) })
  expect(api.joinRoom).toHaveBeenCalledTimes(1)
  expect(JSON.parse(localStorage.getItem('corvoicer.preferences.v1')!).rememberedName).toBe('Alice')
})
