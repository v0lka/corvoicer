import { act, renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { STREAM_IDENTITY_PREFIX, type StreamState } from '../../types'
import { api } from '../../services/api'
import { loadSessionFromStorage, useRoomStore } from '../../stores/roomStore'
import { useStreamStore } from '../../stores/streamStore'
import { useStreamActions } from '../useStreamActions'

vi.mock('../../services/api', () => ({
  api: {
    startStream: vi.fn(),
    stopStream: vi.fn(),
    streamSlot: vi.fn(),
  },
}))

const startStreamResult = {
  stream_session_id: 'ss-1',
  whip_url: 'https://whip.example/1',
  whip_bearer_token: 'token-1',
  ingress_id: 'ingress-1',
  ingress_participant_identity: `${STREAM_IDENTITY_PREFIX}room-1`,
}

beforeEach(() => {
  localStorage.clear()
  useRoomStore.getState().reset()
  useRoomStore.getState().setRoomInfo('room-1', 'participant-1', 'owner')
  useStreamStore.setState({
    state: 'IDLE',
    error: null,
    whipInfo: null,
    streamSessionId: null,
  })
  vi.mocked(api.startStream).mockReset()
  vi.mocked(api.stopStream).mockReset()
})

describe('useStreamActions startStream transitions', () => {
  it('moves IDLE -> PROVISIONING -> AWAITING_STREAM and persists the WHIP info', async () => {
    let stateWhileCallingApi: StreamState | null = null
    vi.mocked(api.startStream).mockImplementation(async () => {
      stateWhileCallingApi = useStreamStore.getState().state
      return startStreamResult
    })

    const { result } = renderHook(() => useStreamActions(0))
    await act(async () => {
      await result.current.startStream()
    })

    expect(stateWhileCallingApi).toBe('PROVISIONING')
    expect(useStreamStore.getState().state).toBe('AWAITING_STREAM')
    expect(useStreamStore.getState().streamSessionId).toBe('ss-1')
    expect(useStreamStore.getState().whipInfo).toEqual({
      whip_url: 'https://whip.example/1',
      whip_bearer_token: 'token-1',
    })
    expect(loadSessionFromStorage()).toMatchObject({
      roomId: 'room-1',
      streamSessionId: 'ss-1',
      whipInfo: { whip_url: 'https://whip.example/1', whip_bearer_token: 'token-1' },
    })
  })

  it('moves to FAILED when the start call fails', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.mocked(api.startStream).mockRejectedValue(new Error('stream slot occupied'))

    const { result } = renderHook(() => useStreamActions(0))
    await act(async () => {
      await result.current.startStream()
    })

    expect(useStreamStore.getState().state).toBe('FAILED')
    expect(useStreamStore.getState().streamSessionId).toBeNull()
  })

  it('applies a start result after a transient snapshot loss while rights are unknown', async () => {
    let reply!: (result: typeof startStreamResult) => void
    vi.mocked(api.startStream).mockReturnValue(
      new Promise((resolve) => {
        reply = resolve
      })
    )
    const { result, rerender } = renderHook(
      ({ version, known }) => useStreamActions(version, known),
      { initialProps: { version: 5 as number | null, known: true } }
    )
    let started!: Promise<void>
    act(() => {
      started = result.current.startStream()
    })
    rerender({ version: null, known: false })
    rerender({ version: 5, known: true })
    await act(async () => {
      reply(startStreamResult)
      await started
    })

    expect(useStreamStore.getState()).toMatchObject({
      state: 'AWAITING_STREAM',
      streamSessionId: 'ss-1',
      whipInfo: { whip_url: 'https://whip.example/1', whip_bearer_token: 'token-1' },
    })
  })
})

describe('useStreamActions stopStream transitions', () => {
  const seedLiveStream = () => {
    useStreamStore.getState().setStreamStartInfo('ss-1', {
      whip_url: 'https://whip.example/1',
      whip_bearer_token: 'token-1',
    })
    useStreamStore.getState().setState('LIVE')
  }

  it('moves LIVE -> STOPPING -> IDLE (via reset) and clears the persisted stream info', async () => {
    seedLiveStream()
    let stateWhileCallingApi: StreamState | null = null
    vi.mocked(api.stopStream).mockImplementation(async () => {
      stateWhileCallingApi = useStreamStore.getState().state
      return { stopped: true }
    })

    const { result } = renderHook(() => useStreamActions(0))
    await act(async () => {
      await result.current.stopStream()
    })

    expect(stateWhileCallingApi).toBe('STOPPING')
    expect(useStreamStore.getState().state).toBe('IDLE')
    expect(useStreamStore.getState().streamSessionId).toBeNull()
    expect(useStreamStore.getState().whipInfo).toBeNull()
    expect(loadSessionFromStorage()).toMatchObject({
      roomId: 'room-1',
      whipInfo: null,
      streamSessionId: null,
    })
  })

  it('keeps the active stream for retry and surfaces the stop failure', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    seedLiveStream()
    vi.mocked(api.stopStream).mockRejectedValue(new Error('stop failed'))

    const { result } = renderHook(() => useStreamActions(0))
    await act(async () => {
      await result.current.stopStream()
    })

    expect(useStreamStore.getState().state).toBe('LIVE')
    expect(useStreamStore.getState().error).toBeTruthy()
  })

  it('does nothing when there is no stream session to stop', async () => {
    const { result } = renderHook(() => useStreamActions(0))
    await act(async () => {
      await result.current.stopStream()
    })

    expect(api.stopStream).not.toHaveBeenCalled()
    expect(useStreamStore.getState().state).toBe('IDLE')
  })
})

it('reserves once, keeps credentials on unconfirmed stop and clears them after a confirmed free slot', async () => {
  vi.mocked(api.startStream).mockResolvedValue(startStreamResult)
  vi.mocked(api.stopStream).mockResolvedValue({ stopped: false })
  vi.mocked(api.streamSlot).mockResolvedValueOnce(true).mockResolvedValueOnce(false)
  const { result } = renderHook(() => useStreamActions(0))
  await act(async () => {
    await Promise.all([result.current.startStream(), result.current.startStream()])
  })
  expect(api.startStream).toHaveBeenCalledTimes(1)
  await act(async () => {
    await result.current.stopStream()
  })
  expect(useStreamStore.getState()).toMatchObject({
    state: 'AWAITING_STREAM',
    error: 'stop',
    streamSessionId: 'ss-1',
  })
  await act(async () => {
    await result.current.checkStream()
  })
  expect(useStreamStore.getState()).toMatchObject({ error: 'occupied', whipInfo: expect.any(Object) })
  await act(async () => {
    await result.current.checkStream()
  })
  expect(useStreamStore.getState()).toMatchObject({ state: 'IDLE', streamSessionId: null, whipInfo: null })
})

it('reconciles an abandoned reservation for waiting viewers without granting owner controls', async () => {
  vi.useFakeTimers()
  try {
    useRoomStore.setState({ role: 'member' })
    useStreamStore.setState({ state: 'AWAITING_STREAM', streamSessionId: 'pending' })
    vi.mocked(api.streamSlot).mockResolvedValue(false)
    const { result } = renderHook(() => useStreamActions(null))
    await act(async () => {
      await result.current.stopStream()
      await vi.advanceTimersByTimeAsync(15000)
    })
    expect(api.stopStream).not.toHaveBeenCalled()
    expect(useStreamStore.getState().state).toBe('IDLE')
  } finally {
    vi.useRealTimers()
  }
})
