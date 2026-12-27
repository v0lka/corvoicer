import { act, render, renderHook, waitFor } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'

import { Cinema } from '../../components/Cinema'
import { usePreferences } from '../../stores/preferences'
import { DelegationContext } from '../useDelegation'
import { api, ApiError } from '../../services/api'
import { useRoomStore } from '../../stores/roomStore'
import type { CinemaView } from '../../types'
import { canRepeat, isNewer, remaining, useCinema } from '../useCinema'

const view: CinemaView = {
  version: 3,
  context_version: 2,
  phase: 'checking',
  title: '',
  reason: '',
  server_time: '2026-01-02T00:00:00Z',
  deadline: null,
  people: [{ name: 'Sam', self: true, host: false, status: '', request: '', issue: '' }],
  poll: null,
}
beforeEach(() => {
  useRoomStore.setState({ participantId: 'me', roomId: 'room', liveConnected: true, reconnecting: false })
})

it('compares server revisions first and measures only elapsed local time', () => {
  const sample = { ...view, phase: 'countdown' as const, deadline: '2026-01-02T00:00:06Z' }
  expect(remaining({ view: sample, received: 100 }, 100)).toBe(6)
  expect(remaining({ view: sample, received: 100 }, 3100)).toBe(3)
  expect(remaining({ view: sample, received: 100 }, 9000)).toBe(0)
  expect(isNewer(view, { ...sample, version: 2, server_time: '2026-01-02T00:00:02Z' })).toBe(false)
  expect(isNewer(view, { ...view, server_time: '2026-01-01T23:59:59Z' })).toBe(false)
  expect(isNewer(sample, { ...view, version: 4 })).toBe(true)
})

it('retries only an unchanged personal answer in the same round', async () => {
  const fresh = { ...view, version: 4 }
  const change = { action: 'status' as const, value: 'ready' }
  expect(canRepeat(change, view, { ...fresh, context_version: 4 })).toBe(false)
  expect(canRepeat({ action: 'countdown' }, view, fresh)).toBe(false)
  expect(canRepeat(change, view, { ...fresh, people: [{ ...view.people[0], issue: 'video' }] })).toBe(false)
  const calls = vi
    .spyOn(api, 'cinema')
    .mockResolvedValueOnce(view)
    .mockRejectedValueOnce(new ApiError('conflict', 409, 'CINEMA_VERSION'))
    .mockResolvedValueOnce(fresh)
    .mockResolvedValueOnce({ ...view, version: 5 })
  const { result } = renderHook(useCinema)
  await waitFor(() => expect(result.current.view).toEqual(view))
  await act(async () => {
    expect(await result.current.send(change)).toBe(true)
  })
  expect(calls.mock.calls.map(([, c]) => c.version)).toEqual([undefined, 3, undefined, 4])
  expect(result.current.view?.version).toBe(5)
  calls.mockRestore()
})

it('discards an old in-flight response on reconnect', async () => {
  let resolve!: (v: CinemaView) => void
  const old = new Promise<CinemaView>((r) => {
    resolve = r
  })
  const calls = vi
    .spyOn(api, 'cinema')
    .mockReturnValueOnce(old)
    .mockResolvedValueOnce({ ...view, version: 6, phase: 'waiting' })
  const { result } = renderHook(useCinema)
  act(() => useRoomStore.setState({ reconnecting: true }))
  expect(calls.mock.calls[0][2]?.aborted).toBe(true)
  act(() => useRoomStore.setState({ reconnecting: false }))
  await waitFor(() => expect(result.current.view?.phase).toBe('waiting'))
  await act(async () => resolve({ ...view, phase: 'countdown' }))
  expect(result.current.view?.phase).toBe('waiting')
  calls.mockRestore()
})

it.each([
  ['countdown', true, 'Ask the broadcaster to start or resume the film.'],
  ['countdown', false, 'Start or resume the film manually in your source.'],
  ['break', false, 'Pause the film manually in your source.'],
] as const)('shows %s instructions for owner=%s', async (phase, host, text) => {
  usePreferences.setState({ language: 'en' })
  vi.spyOn(api, 'cinema').mockResolvedValue({ ...view, phase, people: [{ ...view.people[0], host }] })
  const access = {
    busy: false, failed: false, change: vi.fn(),
    view: { state: 'accepted' as const, can_broadcast: !host, selected: !host, occupied: true,
      target_name: 'Sam', target_id: 'p', own_stream_id: '', version: 1 },
  }
  const screen = render(
    <DelegationContext.Provider value={access}>
      <Cinema room={null} setTheater={vi.fn()} />
    </DelegationContext.Provider>
  )
  expect(await screen.findByText(text)).toBeTruthy()
  if (!host) expect(screen.queryByText('Cancel countdown')).toBeNull()
  screen.unmount()
})
