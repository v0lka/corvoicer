import { beforeEach, describe, expect, it } from 'vitest'
import type { ChatMessage } from '../../types'
import { useChatStore } from '../chatStore'

const msg = (id: string, overrides: Partial<ChatMessage> = {}): ChatMessage => ({
  message_id: id,
  author_id: 'participant-1',
  client_message_id: id,
  text: `text-${id}`,
  created_at: '2026-01-01T00:00:00.000Z',
  display_name: 'Alice',
  ...overrides,
})

const ids = () => useChatStore.getState().messages.map((m) => m.message_id)

beforeEach(() => {
  useChatStore.getState().reset()
})

describe('chatStore.loadMessages', () => {
  it('reverses the newest-first server page into chronological order', () => {
    useChatStore.getState().loadMessages([msg('m2'), msg('m1')], true)

    expect(ids()).toEqual(['m1', 'm2'])
    expect(useChatStore.getState().historyLoaded).toBe(true)
    expect(useChatStore.getState().hasMoreHistory).toBe(true)
  })

  it('records hasMoreHistory=false when the page is the last one', () => {
    useChatStore.getState().loadMessages([msg('m1')], false)

    expect(useChatStore.getState().hasMoreHistory).toBe(false)
  })
})

describe('chatStore.prependMessages', () => {
  it('prepends an older page in front of the messages already rendered', () => {
    useChatStore.getState().loadMessages([msg('m4'), msg('m3')], true)

    // Older page arrives newest-first (DESC) from the server.
    useChatStore.getState().prependMessages([msg('m2'), msg('m1')], false)

    expect(ids()).toEqual(['m1', 'm2', 'm3', 'm4'])
    expect(useChatStore.getState().hasMoreHistory).toBe(false)
  })

  it('drops messages already present, matched by message_id or client_message_id', () => {
    useChatStore.getState().loadMessages([msg('m3'), msg('m2')], true)

    // Older page, newest-first, with both dedupe keys exercised.
    useChatStore.getState().prependMessages(
      [
        msg('server-1', { client_message_id: 'm2' }), // duplicate by client_message_id
        msg('m2'), // duplicate by message_id
        msg('m1'),
      ],
      false
    )

    expect(ids()).toEqual(['m1', 'm2', 'm3'])
  })

  it('drops duplicates inside the same page', () => {
    useChatStore.getState().loadMessages([msg('m3')], true)

    useChatStore.getState().prependMessages([msg('m2'), msg('m1'), msg('m1')], false)

    expect(ids()).toEqual(['m1', 'm2', 'm3'])
  })

  it('adds nothing when every message of the page is already known', () => {
    useChatStore.getState().loadMessages([msg('m2'), msg('m1')], true)

    useChatStore.getState().prependMessages([msg('m2'), msg('m1')], false)

    expect(ids()).toEqual(['m1', 'm2'])
    expect(useChatStore.getState().hasMoreHistory).toBe(false)
  })
})

describe('chatStore.addMessage', () => {
  it('ignores a message whose message_id or client_message_id is already stored', () => {
    useChatStore.getState().loadMessages([msg('m1')], false)

    useChatStore.getState().addMessage(msg('m1', { client_message_id: 'other' }))
    useChatStore.getState().addMessage(msg('other', { client_message_id: 'm1' }))

    expect(ids()).toEqual(['m1'])
  })
})

describe('chatStore.reset', () => {
  it('clears messages, historyLoaded and hasMoreHistory', () => {
    useChatStore.getState().loadMessages([msg('m1')], true)

    useChatStore.getState().reset()

    expect(useChatStore.getState().messages).toEqual([])
    expect(useChatStore.getState().historyLoaded).toBe(false)
    expect(useChatStore.getState().hasMoreHistory).toBe(false)
  })
})

it('reconciles an older source, tombstone, quote, pin and late deliveries silently', () => {
  const chat = useChatStore.getState()
  const a = msg('a', { revision: 1 })
  const b = msg('b', { reply_to: 'a', quote: a.text, revision: 2 })
  chat.receive(a)
  chat.loadMessages([b, a])
  chat.apply({ revision: 2, pin: a, messages: [b, a] }, 'initial')
  const changed = { ...a, text: 'ok ||hidden||', edited: true, revision: 3 }
  chat.apply({ revision: 3, pin: changed, messages: [changed] }, 'sync')
  expect(useChatStore.getState().messages[1].quote?.trim()).toBe('ok')
  expect(chat.receive(changed)).toBe(false)
  chat.apply({ revision: 4, pin: null, messages: [{ ...a, text: '', revision: 4, deleted: true }] }, 'command')
  chat.apply({ revision: 3, pin: changed, messages: [changed] }, 'sync')
  chat.loadMessages([b, a])
  expect(chat.receive(a)).toBe(false)
  expect(useChatStore.getState()).toMatchObject({
    pin: null,
    unread: 1,
    recent: [],
    messages: [{ text: '', deleted: true }, { quote: '' }],
  })
})

it('uses insertion sequence even if replies and newer revisions arrive out of order', () => {
  const store = useChatStore.getState()
  const a = msg('z', { sequence: 1, revision: 1 })
  const b = msg('a', { sequence: 2, revision: 2, reply_to: 'z' })
  store.loadMessages([b])
  store.apply({ messages: [{ ...a, revision: 3, edited: true }, b], revision: 3, more: false }, 'sync')
  expect(ids()).toEqual(['z', 'a'])
  store.prependMessages([a])
  expect(ids()).toEqual(['z', 'a'])
  expect(useChatStore.getState().messages[0].edited).toBe(true)
})
