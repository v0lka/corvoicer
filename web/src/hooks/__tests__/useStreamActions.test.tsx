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

    const { result } = renderHook(() => useStreamActions())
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

    const { result } = renderHook(() => useStreamActions())
    await act(async () => {
      await result.current.startStream()
    })

    expect(useStreamStore.getState().state).toBe('FAILED')
    expect(useStreamStore.getState().streamSessionId).toBeNull()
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

    const { result } = renderHook(() => useStreamActions())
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

  it('still returns to IDLE when the stop call fails', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    seedLiveStream()
    vi.mocked(api.stopStream).mockRejectedValue(new Error('stop failed'))

    const { result } = renderHook(() => useStreamActions())
    await act(async () => {
      await result.current.stopStream()
    })

    expect(useStreamStore.getState().state).toBe('IDLE')
  })

  it('does nothing when there is no stream session to stop', async () => {
    const { result } = renderHook(() => useStreamActions())
    await act(async () => {
      await result.current.stopStream()
    })

    expect(api.stopStream).not.toHaveBeenCalled()
    expect(useStreamStore.getState().state).toBe('IDLE')
  })
})
