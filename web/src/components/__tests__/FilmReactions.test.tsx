import { act, fireEvent, render, screen } from '@testing-library/react'
import { RoomEvent, type Room } from 'livekit-client'
import { afterEach, expect, it, vi } from 'vitest'

import { FilmReactions } from '../FilmReactions'

afterEach(() => {
  vi.useRealTimers()
})

it('throttles each sender, groups matching reactions for three seconds and ignores arbitrary packets', () => {
  vi.useFakeTimers()
  const a = { identity: 'a' },
    b = { identity: 'b' }
  const publishData = vi.fn().mockResolvedValue(undefined)
  let receive!: (data: Uint8Array, p: typeof a, kind: unknown, topic: string) => void
  const room = {
    localParticipant: { identity: 'me', publishData },
    remoteParticipants: new Map([
      ['a', a],
      ['b', b],
    ]),
    on(event: RoomEvent, fn: typeof receive) {
      if (event === RoomEvent.DataReceived) receive = fn
    },
    off: vi.fn(),
  } as unknown as Room
  const { rerender } = render(<FilmReactions room={room} hidden={false} setHidden={vi.fn()} />)
  const button = screen.getByRole('button', { name: 'Love' })
  fireEvent.click(button)
  fireEvent.click(button)
  expect(publishData).toHaveBeenCalledTimes(1)
  const emit = (p: typeof a, bytes = [0], topic = 'corvoicer.cinema.reaction.v1') =>
    receive(Uint8Array.from(bytes), p, undefined, topic)
  act(() => {
    emit({ identity: 'a' })
    emit(a, [0, 0])
    emit(b, [0], 'other')
    emit(b, [99])
    emit(a)
    emit(a)
    emit(b)
  })
  expect(screen.getByText('❤️ × 3')).toBeTruthy()
  act(() => vi.advanceTimersByTime(2000))
  fireEvent.click(button)
  expect(publishData).toHaveBeenCalledTimes(2)
  expect(screen.getByText('❤️ × 4')).toBeTruthy()
  act(() => vi.advanceTimersByTime(1000))
  expect(screen.queryByText(/×/)).toBeNull()
  rerender(<FilmReactions room={room} hidden setHidden={vi.fn()} />)
  act(() => emit(a))
  expect(screen.queryByText(/×/)).toBeNull()
  expect(screen.queryByRole('button', { name: 'Love' })).toBeNull()
})
