import { act, renderHook, waitFor } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'

import { api } from '../../services/api'
import { useRoomStore, loadSessionFromStorage, saveSessionToStorage } from '../../stores/roomStore'
import { useStreamStore } from '../../stores/streamStore'
import { useListening } from '../../stores/listening'
import type { DelegationView, StartStreamResult } from '../../types'
import { useDelegation } from '../useDelegation'
import { useStreamActions } from '../useStreamActions'

vi.mock('../../services/api', () => ({ api: { delegation: vi.fn(), startStream: vi.fn(), stopStream: vi.fn() } }))

const guest: DelegationView = {
  state: 'owner',
  version: 4,
  target_id: '',
  target_name: '',
  can_broadcast: false,
  selected: false,
  occupied: false,
  own_stream_id: '',
}
const broadcaster: DelegationView = {
  ...guest,
  state: 'accepted',
  version: 3,
  target_id: 'public',
  target_name: 'Alex',
  can_broadcast: true,
  selected: true,
}
const slot: StartStreamResult = {
  stream_session_id: 'slot',
  ingress_id: 'ingress',
  ingress_participant_identity: 'stream:room',
  whip_bearer_token: crypto.randomUUID(),
  whip_url: 'https://example.test',
}

function useControls() {
  const access = useDelegation()
  const controls = useStreamActions(
    access.view?.can_broadcast ? access.view.version : null,
    access.view !== undefined
  )
  return { ...access, ...controls }
}
beforeEach(() => {
  vi.resetAllMocks()
  useRoomStore.getState().reset()
  useRoomStore.getState().setRoomInfo('room', 'participant', 'member')
  useRoomStore.setState({ state: 'CONNECTED', liveConnected: true })
  useStreamStore.getState().reset()
  useListening.setState({ streamMuted: false })
  vi.mocked(api.delegation).mockResolvedValue(broadcaster)
  vi.mocked(api.startStream).mockResolvedValue(slot)
})
it('only enables OBS after acceptance and drops its data on offline revocation without touching playback', async () => {
  vi.mocked(api.delegation).mockResolvedValueOnce({
    ...broadcaster,
    state: 'pending',
    can_broadcast: false,
    version: 2,
  })
  const { result } = renderHook(useControls)
  await waitFor(() => expect(result.current.view?.state).toBe('pending'))
  await act(async () => {
    await result.current.startStream()
    result.current.change('accept')
  })
  expect(api.startStream).not.toHaveBeenCalled()
  expect(api.delegation).toHaveBeenLastCalledWith(
    'room',
    expect.objectContaining({ action: 'accept', version: 2 }),
    expect.any(AbortSignal)
  )
  expect(useListening.getState().streamMuted).toBe(true)
  await act(() => result.current.startStream())
  expect(api.startStream).toHaveBeenCalledWith('room', 'participant', 3)
  expect(loadSessionFromStorage()?.whipInfo).toBeTruthy()
  act(() => {
    useStreamStore.setState({ sourceSince: 45, state: 'LIVE' })
    useRoomStore.setState({ reconnecting: true })
  })
  // A reconnect does not revoke the working grant: the snapshot survives.
  expect(result.current.view).toEqual(broadcaster)
  expect(result.current.wasAssigned).toBe(true)
  vi.mocked(api.delegation).mockResolvedValue(guest)
  await act(async () => {
    useRoomStore.setState({ reconnecting: false })
  })
  expect(result.current.view).toEqual(guest)
  await act(() => result.current.stopStream())
  expect(api.stopStream).not.toHaveBeenCalled()
  expect(loadSessionFromStorage()?.whipInfo).toBeNull()
  expect(useStreamStore.getState()).toMatchObject({
    state: 'LIVE',
    sourceSince: 45,
    streamSessionId: null,
    whipInfo: null,
  })
})
it('keeps the last known rights when a poll fails instead of blocking control', async () => {
  vi.mocked(api.delegation)
    .mockResolvedValueOnce(broadcaster)
    .mockRejectedValueOnce(new Error('network'))
  const { result } = renderHook(useControls)
  await waitFor(() => expect(result.current.view).toEqual(broadcaster))
  await act(async () => {
    result.current.change('sync')
  })
  expect(result.current.failed).toBe(true)
  expect(result.current.view).toEqual(broadcaster)
  await act(() => result.current.startStream())
  expect(api.startStream).toHaveBeenCalledWith('room', 'participant', 3)
})
it('rejects a late WHIP response after a permission change', async () => {
  let reply!: (s: StartStreamResult) => void
  vi.mocked(api.startStream).mockReturnValue(
    new Promise((resolve) => {
      reply = resolve
    })
  )
  const { result } = renderHook(useControls)
  await waitFor(() => expect(result.current.view).toEqual(broadcaster))
  act(() => {
    void result.current.startStream()
  })
  vi.mocked(api.delegation).mockResolvedValue(guest)
  await act(async () => {
    result.current.change('sync')
  })
  await act(async () => {
    reply(slot)
  })
  expect(useStreamStore.getState().state).toBe('IDLE')
  expect(loadSessionFromStorage()?.whipInfo).toBeNull()
})
it('fails closed until sync and recovers stop controls without replaying the key', async () => {
  vi.mocked(api.delegation)
    .mockRejectedValueOnce(new Error())
    .mockResolvedValue({ ...broadcaster, occupied: true, own_stream_id: 'slot' })
  const { result } = renderHook(useControls)
  await waitFor(() => expect(result.current.failed).toBe(true))
  await act(() => result.current.startStream())
  expect(api.startStream).not.toHaveBeenCalled()
  await act(async () => {
    result.current.change('sync')
  })
  expect(useStreamStore.getState()).toMatchObject({ streamSessionId: 'slot', whipInfo: null })
  vi.mocked(api.stopStream).mockResolvedValue({ stopped: true })
  await act(() => result.current.stopStream())
  expect(api.stopStream).toHaveBeenCalledWith('room', 'participant', 'slot')
})
it('never saves a key under another tab’s session', async () => {
  const { result } = renderHook(useControls)
  await waitFor(() => expect(result.current.view).toEqual(broadcaster))
  const other = { ...loadSessionFromStorage()!, participantId: 'other' }
  saveSessionToStorage(other)
  await act(() => result.current.startStream())
  expect(useStreamStore.getState().whipInfo).toBeTruthy()
  expect(loadSessionFromStorage()).toEqual(other)
})

it('shows preparation to an existing viewer without a private stream ID and clears it on cancellation', async () => {
  vi.mocked(api.delegation).mockResolvedValue(guest)
  const { result } = renderHook(useControls)
  await waitFor(() => expect(result.current.view).toEqual(guest))
  vi.mocked(api.delegation).mockResolvedValueOnce({ ...guest, occupied: true })
  await act(async () => { result.current.change('sync') })
  expect(useStreamStore.getState()).toMatchObject({ state: 'AWAITING_STREAM', streamSessionId: null, whipInfo: null })
  await act(async () => { result.current.change('sync') })
  expect(useStreamStore.getState().state).toBe('IDLE')
})
