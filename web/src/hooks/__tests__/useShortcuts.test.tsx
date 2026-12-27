import { act, fireEvent, renderHook } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'

import { useRoomStore } from '../../stores/roomStore'
import { savePreferences, usePreferences } from '../../stores/preferences'
import { useShortcuts } from '../useShortcuts'
import { useVoiceChat } from '../useVoiceChat'
import type { Room } from 'livekit-client'
import { useParticipantStore } from '../../stores/participantStore'

beforeEach(() => {
  savePreferences({}, true)
  useRoomStore.setState({ participantId: 'me', liveConnected: true, reconnecting: false })
})

it('respects disabled and remapped commands, typing, player focus and browser shortcuts', () => {
  const toggle = vi.fn()
  renderHook(() => useShortcuts(true, false, toggle, vi.fn()))
  const field = document.createElement('textarea')
  document.body.append(field)
  fireEvent.keyDown(field, { code: 'KeyM' })
  field.remove()
  fireEvent.keyDown(window, { code: 'KeyM', metaKey: true })
  fireEvent.keyDown(window, { code: 'KeyM', isComposing: true })
  expect(fireEvent.keyDown(window, { code: 'ArrowUp' })).toBe(true)
  act(() => savePreferences({ keys: { ...usePreferences.getState().keys, mic: 'KeyX', chat: '' } }))
  fireEvent.keyDown(window, { code: 'KeyM' })
  expect(fireEvent.keyDown(window, { code: 'KeyC' })).toBe(true)
  expect(toggle).not.toHaveBeenCalled()
  fireEvent.keyDown(window, { code: 'KeyX' })
  expect(toggle).toHaveBeenCalledOnce()
})

it.each(['up', 'blur', 'owner', 'offline', 'change'])('releases hold on %s', (reason) => {
  const set = vi.fn()
  const { result, rerender } = renderHook((blocked: boolean) => useShortcuts(true, blocked, vi.fn(), set), {
    initialProps: false,
  })
  act(() => result.current.changeMode(true))
  set.mockClear()
  fireEvent.keyDown(window, { code: 'KeyP' })
  fireEvent.keyDown(window, { code: 'KeyP', repeat: true })
  if (reason === 'up') fireEvent.keyUp(window, { code: 'KeyP' })
  if (reason === 'blur') fireEvent.blur(window)
  if (reason === 'offline') act(() => useRoomStore.getState().setReconnecting(true))
  if (reason === 'owner') rerender(true)
  if (reason === 'change') act(() => result.current.changeMode(false))
  expect(set.mock.calls[0]).toEqual([true])
  expect(set).toHaveBeenLastCalledWith(false)
  expect(result.current.pressed).toBe(false)
})

it('forces a late SDK enable off when the owner has muted the participant', async () => {
  const initial = { identity: 'me', displayName: 'Me', isLocal: true, isSpeaking: false, isMutedByOwner: false }
  useParticipantStore.getState().setParticipants([initial])
  let finish!: () => void
  const mic = vi.fn().mockReturnValueOnce(
    new Promise<void>((resolve) => {
      finish = resolve
    })
  )
  const room = { localParticipant: { identity: 'me', setMicrophoneEnabled: mic } } as unknown as Room
  const { result } = renderHook(() => useVoiceChat(room))
  let pending!: Promise<void>
  act(() => {
    pending = result.current.setMic(true)
  })
  act(() => useParticipantStore.getState().setMutedByOwner('me', true))
  await act(async () => {
    finish()
    await pending
  })
  expect(mic).toHaveBeenLastCalledWith(false)
  expect(result.current.micEnabled).toBe(false)
})
