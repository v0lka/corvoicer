import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { RemoteTrack } from 'livekit-client'

import { useChatStore } from '../../stores/chatStore'
import { initListening } from '../../stores/listening'
import { useParticipantStore } from '../../stores/participantStore'
import { useStreamStore } from '../../stores/streamStore'
import { signalLabel, elapsed } from '../../utils/broadcast'
import { RoomDeck } from '../RoomDeck'
import { VideoPanel } from '../VideoPanel'
import { BroadcastControls } from '../BroadcastControls'
import { distinguish } from '../Team'

beforeEach(() => {
  vi.useFakeTimers()
  initListening()
  useChatStore.getState().reset()
  useParticipantStore.getState().reset()
  useStreamStore.getState().reset()
})
afterEach(() => {
  Reflect.deleteProperty(document, 'fullscreenElement')
  vi.useRealTimers()
})

function full(mic = false) {
  const { container } = render(
    <RoomDeck
      mic={mic}
      header={null}
      actions={null}
      tools={<button>Tools</button>}
      theater={false}
      chat={{ onSend: vi.fn(), disabled: false }}
    >
      Player
    </RoomDeck>
  )
  const deck = container.querySelector('[data-player]')!
  Object.defineProperty(document, 'fullscreenElement', { configurable: true, value: deck })
  fireEvent(document, new Event('fullscreenchange'))
  act(() => {
    useChatStore.getState().receive({
      message_id: '1',
      client_message_id: '1',
      author_id: '1',
      text: 'Hi ||ending||',
      created_at: new Date().toISOString(),
    })
  })
  return deck
}

it('keeps player sound and local pause independent and updates the accessible action', () => {
  const audio = document.createElement('audio')
  audio.play = vi.fn().mockResolvedValue(undefined)
  const track = { attach: () => audio, detach: vi.fn() } as unknown as RemoteTrack
  render(<VideoPanel streamTrack={null} streamAudioTrack={track} phrases={vi.fn()} />)
  const click = (name: string) => fireEvent.click(screen.getByRole('button', { name }))
  click('Mute broadcast')
  expect(audio.muted).toBe(true)
  click('Unmute broadcast')
  expect(audio.muted).toBe(false)
  click('Pause viewing')
  expect(audio.muted).toBe(true)
  click('Return to live')
  expect(audio.muted).toBe(false)
})

it('hides spoilers, expires overlays and warns before the live microphone indicator disappears', () => {
  const deck = full(true)
  const notices = deck.querySelector('.notices')!
  expect(notices.textContent).toContain('Hi')
  expect(notices.textContent).not.toContain('ending')
  act(() => vi.advanceTimersByTime(3000))
  expect(screen.getByRole('alert').textContent).toContain('Microphone')
  expect(deck.classList.contains('is-idle')).toBe(false)
  act(() => vi.advanceTimersByTime(3000))
  expect(notices.textContent).toBe('')
  expect(deck.classList.contains('is-idle')).toBe(true)
  fireEvent.pointerMove(deck)
  expect(deck.classList.contains('is-idle')).toBe(false)
})

it('groups the panel openers, keeps the full unread count accessible and restores focus on collapse', () => {
  const deck = full()
  act(() => useChatStore.setState({ unread: 123 }))
  const conversation = within(screen.getByRole('group', { name: 'Conversation' }))
  const chat = conversation.getByRole('button', { name: 'Chat · 123' })
  expect(chat.textContent).toBe('99+')
  expect(chat.getAttribute('aria-keyshortcuts')).toBe('C')
  const display = within(screen.getByRole('group', { name: 'Display and settings' }))
  expect(display.getByRole('button', { name: 'Overlays' })).toBeTruthy()
  expect(display.queryByRole('button', { name: 'Settings' })).toBeNull()
  fireEvent.click(conversation.getByRole('button', { name: 'People' }))
  expect(screen.queryByRole('group', { name: 'Conversation' })).toBeNull()
  fireEvent.click(deck.querySelector('[data-open-chat]')!)
  act(() => vi.advanceTimersByTime(20))
  expect(document.activeElement).toBe(deck.querySelector('[data-chat-input]'))
  fireEvent.click(screen.getByRole('button', { name: 'Collapse panel' }))
  act(() => vi.advanceTimersByTime(20))
  expect(document.activeElement).toBe(chat)
})

it('shows only the unread count over cinema and keeps controls while typing', () => {
  initListening({ mode: 'cinema' })
  const deck = full()
  act(() => vi.advanceTimersByTime(3000))
  expect(deck.querySelector('.notices')?.textContent).toBe('')
  expect(deck.querySelector('section > button')?.textContent).toContain('1')
  fireEvent.click(deck.querySelector('[data-open-chat]')!)
  act(() => vi.advanceTimersByTime(5000))
  expect(deck.classList.contains('is-idle')).toBe(false)
})

it('numbers namesakes consistently regardless of participant order', () => {
  const people = ['z', 'a'].map((identity) => ({
    identity,
    displayName: 'Sam',
    isSpeaking: false,
    isLocal: false,
    isMutedByOwner: false,
  }))
  for (const order of [people, [...people].reverse()]) {
    const names = distinguish(new Map(order.map((p) => [p.identity, p])))
    expect(names.get('a')?.displayName).toBe('Sam · 1')
    expect(names.get('z')?.displayName).toBe('Sam · 2')
  }
})

it('announces expiry at 15 minutes and excludes the local person from the count', () => {
  initListening({ expires_at: new Date(Date.now() + 901000).toISOString() })
  useParticipantStore.getState().setParticipants(
    [true, false].map((isLocal) => ({
      identity: String(isLocal),
      displayName: 'Person',
      isLocal,
      isSpeaking: false,
      isMutedByOwner: false,
    }))
  )
  render(
    <BroadcastControls
      video={null}
      audio={null}
      canBroadcast={false}
      disabled={false}
      onStartStream={vi.fn()}
      onStopStream={vi.fn()}
      onCheck={vi.fn()}
    />
  )
  expect(screen.getByText('Others in room · 1')).toBeTruthy()
  expect(screen.queryByRole('alert')).toBeNull()
  act(() => vi.advanceTimersByTime(1000))
  expect(screen.getByRole('alert').textContent).toContain('15 min')
  expect(elapsed(0, 3661000)).toBe('01:01:01')
})

it('distinguishes source presence, local playback and browser restrictions', () => {
  const live = {
    state: 'LIVE',
    video: false,
    audio: false,
    blocked: false,
    previewOff: false,
    playing: false,
    paused: false,
    frame: false,
  }
  const label = (overrides: Partial<typeof live>) => signalLabel({ ...live, ...overrides }, (en) => en)
  expect(label({ state: 'AWAITING_STREAM' })).toBe('Waiting for OBS')
  expect(label({ video: true })).toBe('Waiting for media')
  expect(label({ video: true, frame: true })).toBe('Video without audio')
  expect(label({ audio: true })).toContain('Audio only')
  expect(label({ audio: true, blocked: true })).toBe('Browser blocked audio')
  expect(label({ playing: true })).toContain('Preview off')
  expect(label({ previewOff: true })).toContain('Preview off')
  expect(label({ state: 'FAILED' })).toBe('Source disconnected')
  expect(label({ audio: true, video: true, frame: true })).toBe('On air')
})

it('filters by public mention target even with matching names', () => {
  useParticipantStore
    .getState()
    .setParticipants(
      ['a', 'b'].map((identity) => ({
        identity,
        isLocal: identity === 'a',
        displayName: 'Sam',
        isSpeaking: false,
        isMutedByOwner: false,
      }))
    )
  const deck = full()
  fireEvent.click(screen.getByRole('button', { name: 'Overlays' }))
  fireEvent.change(screen.getByRole('combobox'), { target: { value: 'mentions' } })
  act(() => {
    for (const mention_id of ['b', 'a']) {
      useChatStore
        .getState()
        .receive({
          message_id: mention_id,
          client_message_id: mention_id,
          author_id: 'c',
          text: mention_id === 'b' ? '@Sam wrong' : 'right ||ending||',
          mention_id,
          created_at: new Date().toISOString(),
        })
    }
  })
  const text = deck.querySelector('.notices')?.textContent
  expect(text).toContain('right')
  expect(text).not.toContain('wrong')
  expect(text).not.toContain('ending')
})
