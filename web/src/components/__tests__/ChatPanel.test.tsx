import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatPanel } from '../ChatPanel'
import { useChatStore } from '../../stores/chatStore'
import type { ChatMessage } from '../../types'

const msg = (id: string, overrides: Partial<ChatMessage> = {}): ChatMessage => ({
  message_id: id,
  author_id: 'participant-1',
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

it('separates insertion, search and send actions and preserves the draft when opening help', () => {
  renderPanel({ controls: { command: vi.fn(), input: vi.fn(), changed: vi.fn() } })
  const group = (name: string) => within(screen.getByRole('group', { name }))
  for (const name of ['Mention', 'Emoji', 'Phrases'])
    expect(group('Insert into message').getByRole('button', { name })).toBeTruthy()
  expect(group('Send options').getAllByRole('button')).toHaveLength(2)
  const field = screen.getByRole('textbox', { name: 'Message' }) as HTMLTextAreaElement
  fireEvent.change(field, { target: { value: 'draft' } })
  const tools = group('Search and help')
  expect(tools.getByRole('button', { name: 'Search room history' })).toBeTruthy()
  fireEvent.click(tools.getByRole('button', { name: 'Chat shortcuts and formatting' }))
  expect(screen.getByRole('dialog').textContent).toContain('||spoiler||')
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(field.value).toBe('draft')
})

it('keeps message hints inside the context dialog and collapses the pin without unpinning it', async () => {
  const pin = msg('1')
  useChatStore.setState({ pin })
  const command = vi.fn().mockResolvedValue({ messages: [pin] })
  renderPanel({ controls: { command, input: vi.fn(), changed: vi.fn() } })
  fireEvent.click(screen.getByRole('button', { name: 'Collapse pinned message' }))
  expect(screen.queryByText(pin.text)).toBeNull()
  expect(command).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Show pinned message' }))
  fireEvent.click(screen.getByText(pin.text))
  const dialog = within(screen.getByRole('dialog'))
  const actions = within(await dialog.findByRole('group', { name: 'Message from Alice' }))
  fireEvent.focus(actions.getByRole('button', { name: 'Read aloud · Alice' }))
  expect(dialog.getByRole('tooltip').textContent).toBe('Read aloud · Alice')
  fireEvent.click(actions.getByRole('button', { name: 'Message actions · Alice' }))
  fireEvent.click(screen.getByRole('button', { name: 'Reply' }))
  expect(useChatStore.getState().reply?.message_id).toBe(pin.message_id)
  fireEvent.click(screen.getByRole('button', { name: 'Cancel reply' }))
  expect(useChatStore.getState().reply).toBeNull()
})

it('opens history search from the composer and keeps the draft separate from the query', () => {
  const controls = { command: vi.fn(), input: vi.fn(), changed: vi.fn() }
  const chat = renderPanel({ controls })
  const button = () => screen.getByRole('button', { name: 'Search room history' })
  const message = screen.getByRole('textbox', { name: 'Message' }) as HTMLTextAreaElement
  fireEvent.change(message, { target: { value: 'draft' } })
  fireEvent.click(button())
  const query = () => screen.getByRole('textbox', { name: 'Search room history' }) as HTMLInputElement
  fireEvent.change(query(), { target: { value: 'history' } })
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(message.value).toBe('draft')
  fireEvent.click(button())
  expect(query().value).toBe('')
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  chat.rerender(<ChatPanel onSend={vi.fn()} controls={controls} disabled />)
  expect((button() as HTMLButtonElement).disabled).toBe(true)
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

describe('ChatPanel visibility', () => {
  it('restores the reading position after the panel is shown again (display:none resets scrollTop)', () => {
    seed([msg('m2'), msg('m1')], false)
    const panel = renderPanel()
    const el = scrollContainer()
    mockGeometry(el, { scrollHeight: 500, clientHeight: 200 })
    el.scrollTop = 120
    fireEvent.scroll(el)

    panel.rerender(<ChatPanel onSend={vi.fn()} disabled={false} visible={false} />)
    el.scrollTop = 0 // a hidden (display:none) subtree loses its scroll offset
    panel.rerender(<ChatPanel onSend={vi.fn()} disabled={false} visible />)

    expect(el.scrollTop).toBe(120)
  })

  it('follows the latest message on reveal when the reader was at the bottom', () => {
    seed([msg('m2'), msg('m1')], false)
    const panel = renderPanel()
    const el = scrollContainer()
    mockGeometry(el, { scrollHeight: 500, clientHeight: 200 })
    el.scrollTop = 300
    fireEvent.scroll(el)

    panel.rerender(<ChatPanel onSend={vi.fn()} disabled={false} visible={false} />)
    el.scrollTop = 0
    panel.rerender(<ChatPanel onSend={vi.fn()} disabled={false} visible />)

    expect(el.scrollTop).toBe(500)
  })
})

it('counts live rows once, preserves reading position and clears only at the visible end', () => {
  const store = useChatStore.getState()
  seed([msg('old')])
  const panel = renderPanel()
  const el = scrollContainer()
  const geometry = mockGeometry(el, { scrollHeight: 500, clientHeight: 200 })
  el.scrollTop = 265
  fireEvent.scroll(el)
  geometry.scrollHeight = 570
  const next = msg('new', { created_at: '2026-01-03T00:00:00Z' })
  act(() => {
    store.receive(next)
    store.receive(next)
  })
  expect(el.scrollTop).toBe(265)
  expect(el.querySelectorAll('time')).toHaveLength(2)
  expect(el.textContent).toContain(new Date(next.created_at).toLocaleDateString('en', { dateStyle: 'long' }))
  panel.rerender(<ChatPanel onSend={vi.fn()} disabled={false} visible={false} />)
  act(() => {
    store.prependMessages([msg('earlier')])
    store.receive(msg('another'))
  })
  expect(useChatStore.getState().unread).toBe(2)
  panel.rerender(<ChatPanel onSend={vi.fn()} disabled={false} />)
  fireEvent.click(screen.getByRole('button', { name: /↓ 2/ }))
  expect(useChatStore.getState().unread).toBe(0)
})
