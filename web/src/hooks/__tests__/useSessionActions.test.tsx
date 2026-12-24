import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { JoinResult } from '../../types'
import { api } from '../../services/api'
import { useChatStore } from '../../stores/chatStore'
import { useRoomStore } from '../../stores/roomStore'
import { useStreamStore } from '../../stores/streamStore'
import { logger } from '../../utils/logger'
import { useSessionActions } from '../useSessionActions'

vi.mock('../../services/api', () => ({
  api: {
    createRoom: vi.fn(),
    joinRoom: vi.fn(),
    validateAdminToken: vi.fn(),
    stopStream: vi.fn(),
    leaveRoom: vi.fn(),
  },
}))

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
  useRoomStore.setState({
    state: 'NOT_CONNECTED',
    roomId: null,
    participantId: null,
    inviteToken: null,
    role: null,
    reconnecting: false,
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
  it('moves CONNECTING -> CONNECTED and maps a starting active stream to LIVE', async () => {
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
    expect(useStreamStore.getState().state).toBe('LIVE')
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

  it('maps a non-live active stream to IDLE while keeping the stream session id', async () => {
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
    expect(useStreamStore.getState().streamSessionId).toBe('ss-2')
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
      participant_session_id: 'participant-1',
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
