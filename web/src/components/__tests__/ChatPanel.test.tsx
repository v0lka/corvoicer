import { act, fireEvent, render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatPanel } from '../ChatPanel'
import { useChatStore } from '../../stores/chatStore'
import type { ChatMessage } from '../../types'

const msg = (id: string, overrides: Partial<ChatMessage> = {}): ChatMessage => ({
  message_id: id,
  participant_session_id: 'participant-1',
  client_message_id: id,
  text: `text-${id}`,
  created_at: '2026-01-01T00:00:00.000Z',
  display_name: 'Alice',
  ...overrides,
})

const seed = (messages: ChatMessage[], hasMoreHistory = false) => {
  useChatStore.setState({ messages, historyLoaded: true, hasMoreHistory })
}

interface Geometry {
  scrollHeight: number
  clientHeight: number
}

// jsdom has no layout engine: give the scroll container a controllable geometry
// so the component's anchor and autoscroll math can be observed.
const mockGeometry = (el: HTMLElement, geometry: Geometry): Geometry => {
  Object.defineProperty(el, 'scrollHeight', { get: () => geometry.scrollHeight, configurable: true })
  Object.defineProperty(el, 'clientHeight', { get: () => geometry.clientHeight, configurable: true })
  return geometry
}

const scrollContainer = () => screen.getByRole('log')

const renderPanel = (props: Partial<React.ComponentProps<typeof ChatPanel>> = {}) =>
  render(<ChatPanel onSend={vi.fn()} disabled={false} {...props} />)

beforeEach(() => {
  useChatStore.getState().reset()
})

describe('ChatPanel history paging', () => {
  it('requests older messages when the list is scrolled to the top edge', () => {
    seed([msg('m2'), msg('m1')], true)
    const onLoadOlder = vi.fn()
    renderPanel({ onLoadOlder })
    const el = scrollContainer()
    mockGeometry(el, { scrollHeight: 500, clientHeight: 200 })
    el.scrollTop = 0

    fireEvent.scroll(el)

    expect(onLoadOlder).toHaveBeenCalledTimes(1)
  })

  it('does not request older messages while the reader is away from the top edge', () => {
    seed([msg('m2'), msg('m1')], true)
    const onLoadOlder = vi.fn()
    renderPanel({ onLoadOlder })
    const el = scrollContainer()
    mockGeometry(el, { scrollHeight: 500, clientHeight: 200 })
    el.scrollTop = 120

    fireEvent.scroll(el)

    expect(onLoadOlder).not.toHaveBeenCalled()
  })

  it('stops requesting once the history is exhausted (hasMoreHistory=false)', () => {
    seed([msg('m2'), msg('m1')], false)
    const onLoadOlder = vi.fn()
    renderPanel({ onLoadOlder })
    const el = scrollContainer()
    mockGeometry(el, { scrollHeight: 500, clientHeight: 200 })
    el.scrollTop = 0

    fireEvent.scroll(el)

    expect(onLoadOlder).not.toHaveBeenCalled()
  })

  it('shows the top loading indicator and does not re-request while a page is loading', () => {
    seed([msg('m2'), msg('m1')], true)
    const onLoadOlder = vi.fn()
    renderPanel({ onLoadOlder, loadingOlder: true })
    const el = scrollContainer()
    mockGeometry(el, { scrollHeight: 500, clientHeight: 200 })
    el.scrollTop = 0

    fireEvent.scroll(el)

    expect(screen.getByText('Loading older messages...')).toBeTruthy()
    expect(onLoadOlder).not.toHaveBeenCalled()
  })

  it('keeps the visible message anchored when an older page is prepended', () => {
    seed([msg('m3'), msg('m4')], true)
    renderPanel()
    const el = scrollContainer()
    const geometry = mockGeometry(el, { scrollHeight: 500, clientHeight: 200 })
    el.scrollTop = 100
    fireEvent.scroll(el)

    // The older page lands above the viewport: the content grows by 300px.
    geometry.scrollHeight = 800
    act(() => {
      useChatStore.getState().prependMessages([msg('m2'), msg('m1')], true)
    })

    // scrollTop shifts by the added height, so the same message stays on screen.
    expect(el.scrollTop).toBe(400)
  })

  it('starts at the latest message when the first history page arrives', () => {
    renderPanel()
    const el = scrollContainer()
    mockGeometry(el, { scrollHeight: 500, clientHeight: 200 })

    act(() => {
      useChatStore.getState().loadMessages([msg('m2'), msg('m1')], false)
    })

    expect(el.scrollTop).toBe(500)
  })
  it('jumps to the latest message when the rendered list is replaced by the first history page', () => {
    seed([msg('local-1', { not_persisted: true })], true)
    renderPanel()
    const el = scrollContainer()
    const geometry = mockGeometry(el, { scrollHeight: 500, clientHeight: 200 })
    el.scrollTop = 100
    fireEvent.scroll(el)

    geometry.scrollHeight = 700
    act(() => {
      useChatStore.getState().loadMessages([msg('m2'), msg('m1')], false)
    })

    expect(el.scrollTop).toBe(700)
  })
})

describe('ChatPanel autoscroll', () => {
  it('autoscrolls to the bottom when a new message arrives and the reader is at the bottom', () => {
    seed([msg('m1')], false)
    renderPanel()
    const el = scrollContainer()
    const geometry = mockGeometry(el, { scrollHeight: 500, clientHeight: 200 })
    el.scrollTop = 300 // distance to the bottom edge is zero
    fireEvent.scroll(el)

    geometry.scrollHeight = 600
    act(() => {
      useChatStore.getState().addMessage(msg('m2'))
    })

    expect(el.scrollTop).toBe(600)
  })

  it('leaves the scroll position alone when a new message arrives while the reader is scrolled up', () => {
    seed([msg('m1')], false)
    const onLoadOlder = vi.fn()
    renderPanel({ onLoadOlder })
    const el = scrollContainer()
    const geometry = mockGeometry(el, { scrollHeight: 500, clientHeight: 200 })
    el.scrollTop = 50
    fireEvent.scroll(el)

    geometry.scrollHeight = 600
    act(() => {
      useChatStore.getState().addMessage(msg('m2'))
    })

    expect(el.scrollTop).toBe(50)
    expect(onLoadOlder).not.toHaveBeenCalled()
  })
})
