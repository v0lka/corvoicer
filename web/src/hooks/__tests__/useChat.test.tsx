import { act, renderHook, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Room } from 'livekit-client'
import type { ChatMessage, SendMessageResult } from '../../types'
import { requestSpeech } from '../../services/speech'
import { playChatSound } from '../../utils/sounds'
import { api } from '../../services/api'
import { useChatStore } from '../../stores/chatStore'
import { useRoomStore } from '../../stores/roomStore'
import { useChat } from '../useChat'
import { useChatActions } from '../useChatActions'

vi.mock('../../services/speech', () => ({ requestSpeech: vi.fn() }))
vi.mock('livekit-client', () => ({
  RoomEvent: { ChatMessage: 'chatMessage' },
}))

vi.mock('../../utils/sounds', () => ({
  playChatSound: vi.fn(),
}))

vi.mock('../../services/api', () => ({
  api: {
    sendChatMessage: vi.fn(),
    getChatHistory: vi.fn(),
  },
}))

type RoomEventHandler = (...args: unknown[]) => void

const makeRoom = () => {
  const handlers = new Map<string, RoomEventHandler>()
  const sendChatMessage = vi.fn<(text: string) => Promise<void>>()
  const room = {
    localParticipant: {
      identity: 'participant-1',
      name: 'Alice',
      sendText: sendChatMessage,
    },
    registerTextStreamHandler: vi.fn(),
    unregisterTextStreamHandler: vi.fn(),
    on: (event: string, handler: RoomEventHandler) => {
      handlers.set(event, handler)
    },
    off: (event: string) => {
      handlers.delete(event)
    },
  }
  return {
    room: room as unknown as Room,
    sendChatMessage,
    emit: (event: string, ...args: unknown[]) => {
      const handler = handlers.get(event)
      if (handler) handler(...args)
    },
  }
}

const historyMessage = (id: string, text: string): ChatMessage => ({
  message_id: id,
  author_id: 'participant-2',
  client_message_id: id,
  text,
  created_at: '2026-01-01T00:00:00.000Z',
  display_name: 'Bob',
})

beforeEach(() => {
  vi.mocked(requestSpeech).mockReset()
  localStorage.clear()
  useChatStore.getState().reset()
  useRoomStore.getState().reset()
  vi.mocked(api.sendChatMessage).mockReset()
  vi.mocked(api.getChatHistory).mockReset()
})

describe('useChat', () => {
  it('adds an optimistic message with not_persisted=true while the LiveKit send is pending', async () => {
    const { room, sendChatMessage } = makeRoom()
    let resolveSend!: () => void
    sendChatMessage.mockReturnValue(
      new Promise<void>((resolve) => {
        resolveSend = resolve
      })
    )

    const { result } = renderHook(() => useChat(room))
    let pending!: Promise<string>
    act(() => {
      pending = result.current.sendMessage('hello')
    })

    const optimistic = useChatStore.getState().messages
    expect(optimistic).toHaveLength(1)
    expect(optimistic[0]).toMatchObject({
      text: 'hello',
      author_id: 'participant-1',
      display_name: 'Alice',
      not_persisted: true,
    })
    expect(optimistic[0].client_message_id).toBe(optimistic[0].message_id)

    await act(async () => {
      resolveSend()
      await pending
    })

    expect(sendChatMessage).toHaveBeenCalledWith('hello', {
      topic: 'corvoicer.chat.v2',
      attributes: { client_message_id: optimistic[0].client_message_id, tts: '0' },
    })
    expect(useChatStore.getState().messages).toHaveLength(1)
  })

  it('keeps not_persisted=true when the LiveKit send rejects', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { room, sendChatMessage } = makeRoom()
    sendChatMessage.mockRejectedValue(new Error('livekit down'))

    const { result } = renderHook(() => useChat(room))
    await act(async () => {
      await result.current.sendMessage('hello')
    })

    expect(useChatStore.getState().messages).toHaveLength(1)
    expect(useChatStore.getState().messages[0].not_persisted).toBe(true)
  })

  it('ignores empty messages and returns an empty client message id', async () => {
    const { room, sendChatMessage } = makeRoom()

    const { result } = renderHook(() => useChat(room))
    let clientMessageId = 'unset'
    await act(async () => {
      clientMessageId = await result.current.sendMessage('   ')
    })

    expect(clientMessageId).toBe('')
    expect(sendChatMessage).not.toHaveBeenCalled()
    expect(useChatStore.getState().messages).toHaveLength(0)
  })

  it('does nothing when there is no room', async () => {
    const { result } = renderHook(() => useChat(null))
    let clientMessageId = 'unset'
    await act(async () => {
      clientMessageId = await result.current.sendMessage('hello')
    })

    expect(clientMessageId).toBe('')
    expect(useChatStore.getState().messages).toHaveLength(0)
  })

  it('appends incoming remote chat messages and ignores the local echo', () => {
    const { room, emit } = makeRoom()
    renderHook(() => useChat(room))

    act(() => {
      emit(
        'chatMessage',
        { id: 'lk-1', message: 'hi from bob', timestamp: 1700000000000 },
        { identity: 'participant-2', name: 'Bob' }
      )
    })

    expect(useChatStore.getState().messages).toEqual([
      {
        incoming: true,
        requested: false,
        not_persisted: true,
        message_id: 'lk-1',
        author_id: 'participant-2',
        client_message_id: 'lk-1',
        text: 'hi from bob',
        created_at: new Date(1700000000000).toISOString(),
        display_name: 'Bob',
      },
    ])

    act(() => {
      emit(
        'chatMessage',
        { id: 'lk-2', message: 'local echo', timestamp: 1700000000000 },
        { identity: 'participant-1', name: 'Alice' }
      )
    })

    expect(useChatStore.getState().messages).toHaveLength(1)
  })

  it('loads history once, reversed into chronological order', async () => {
    const { room } = makeRoom()
    useRoomStore.getState().setRoomInfo('room-1', 'participant-1', 'owner')
    vi.mocked(api.getChatHistory).mockResolvedValue({
      messages: [historyMessage('m2', 'second'), historyMessage('m1', 'first')],
    })

    const { result } = renderHook(() => useChat(room))
    await act(async () => {
      await result.current.loadHistory()
    })

    expect(api.getChatHistory).toHaveBeenCalledWith('room-1', { limit: 100 }, useRoomStore.getState().participantId)
    expect(useChatStore.getState().messages.map((m) => m.message_id)).toEqual(['m1', 'm2'])
    expect(useChatStore.getState().historyLoaded).toBe(true)

    await act(async () => {
      await result.current.loadHistory()
    })

    expect(api.getChatHistory).toHaveBeenCalledTimes(1)
  })
})

describe('useChat history pagination', () => {
  const seedHistory = (hasMore: boolean) => {
    useChatStore.getState().loadMessages([historyMessage('m2', 'second'), historyMessage('m1', 'first')], hasMore)
  }

  it('requests the page before the oldest message and prepends it without duplicates', async () => {
    useRoomStore.getState().setRoomInfo('room-1', 'participant-1', 'owner')
    seedHistory(true)
    vi.mocked(api.getChatHistory).mockResolvedValue({
      // The server answers newest-first; m1 also repeats to exercise the dedupe.
      messages: [historyMessage('m1', 'first'), historyMessage('m0', 'zeroth')],
    })

    const { result } = renderHook(() => useChat(null))
    await act(async () => {
      await result.current.loadOlder()
    })

    expect(api.getChatHistory).toHaveBeenCalledWith(
      'room-1',
      { limit: 100, before: 'm1' },
      useRoomStore.getState().participantId
    )
    expect(useChatStore.getState().messages.map((m) => m.message_id)).toEqual(['m0', 'm1', 'm2'])
    expect(useChatStore.getState().hasMoreHistory).toBe(false)
    expect(result.current.loadingOlder).toBe(false)
  })

  it('keeps hasMoreHistory=true while pages come back full and ends it on a short page', async () => {
    useRoomStore.getState().setRoomInfo('room-1', 'participant-1', 'owner')
    seedHistory(true)
    const fullPage = Array.from({ length: 100 }, (_, i) => historyMessage(`older-${i}`, `t-${i}`))
    vi.mocked(api.getChatHistory)
      .mockResolvedValueOnce({ messages: fullPage })
      .mockResolvedValueOnce({ messages: [historyMessage('m0', 'zeroth')] })

    const { result } = renderHook(() => useChat(null))
    await act(async () => {
      await result.current.loadOlder()
    })
    expect(useChatStore.getState().hasMoreHistory).toBe(true)

    await act(async () => {
      await result.current.loadOlder()
    })
    expect(useChatStore.getState().hasMoreHistory).toBe(false)
    expect(api.getChatHistory).toHaveBeenCalledTimes(2)
  })

  it('issues no request once the history is exhausted (hasMoreHistory=false)', async () => {
    useRoomStore.getState().setRoomInfo('room-1', 'participant-1', 'owner')
    seedHistory(false)

    const { result } = renderHook(() => useChat(null))
    await act(async () => {
      await result.current.loadOlder()
    })

    expect(api.getChatHistory).not.toHaveBeenCalled()
  })

  it('ignores a second loadOlder while one is already in flight', async () => {
    useRoomStore.getState().setRoomInfo('room-1', 'participant-1', 'owner')
    seedHistory(true)
    let resolvePage!: (value: { messages: ChatMessage[] }) => void
    vi.mocked(api.getChatHistory).mockReturnValue(
      new Promise((resolve) => {
        resolvePage = resolve
      })
    )

    const { result } = renderHook(() => useChat(null))
    let inFlight!: Promise<void>
    act(() => {
      inFlight = result.current.loadOlder()
    })
    expect(result.current.loadingOlder).toBe(true)

    await act(async () => {
      await result.current.loadOlder()
    })
    expect(api.getChatHistory).toHaveBeenCalledTimes(1)

    await act(async () => {
      resolvePage({ messages: [historyMessage('m0', 'zeroth')] })
      await inFlight
    })

    expect(result.current.loadingOlder).toBe(false)
    expect(useChatStore.getState().messages.map((m) => m.message_id)).toEqual(['m0', 'm1', 'm2'])
  })

  it('does not page when history has not been loaded or only optimistic messages exist', async () => {
    useRoomStore.getState().setRoomInfo('room-1', 'participant-1', 'owner')
    const { result } = renderHook(() => useChat(null))
    await act(async () => {
      await result.current.loadOlder()
    })
    expect(api.getChatHistory).not.toHaveBeenCalled()

    useChatStore.setState({
      messages: [{ ...historyMessage('local-1', 'optimistic'), not_persisted: true }],
      historyLoaded: true,
      hasMoreHistory: true,
    })
    await act(async () => {
      await result.current.loadOlder()
    })
    expect(api.getChatHistory).not.toHaveBeenCalled()
  })
})

describe('useChatActions persistence', () => {
  it('keeps not_persisted=true until the server confirms, then clears it', async () => {
    const { room, sendChatMessage } = makeRoom()
    sendChatMessage.mockResolvedValue(undefined)
    useRoomStore.getState().setRoomInfo('room-1', 'participant-1', 'owner')

    let resolveApi!: (value: SendMessageResult) => void
    vi.mocked(api.sendChatMessage).mockReturnValue(
      new Promise<SendMessageResult>((resolve) => {
        resolveApi = resolve
      })
    )

    const { result } = renderHook(() => useChatActions(useChat(room).sendMessage))
    let pending!: Promise<void>
    act(() => {
      pending = result.current.sendChat('hello')
    })

    await waitFor(() => {
      expect(api.sendChatMessage).toHaveBeenCalledTimes(1)
    })

    const optimistic = useChatStore.getState().messages
    expect(optimistic).toHaveLength(1)
    expect(optimistic[0].not_persisted).toBe(true)
    expect(api.sendChatMessage).toHaveBeenCalledWith(
      'room-1',
      'participant-1',
      optimistic[0].client_message_id,
      'hello',
      {}
    )

    await act(async () => {
      resolveApi({ message_id: 'server-1', persisted_at: '2026-01-01T00:00:00Z' })
      await pending
    })

    const persisted = useChatStore.getState().messages[0]
    expect(persisted.not_persisted).toBe(false)
    expect(persisted.message_id).toBe('server-1')
    expect(persisted.client_message_id).toBe(optimistic[0].client_message_id)
  })

  it('leaves not_persisted=true when the persist request fails', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { room, sendChatMessage } = makeRoom()
    sendChatMessage.mockResolvedValue(undefined)
    useRoomStore.getState().setRoomInfo('room-1', 'participant-1', 'owner')
    vi.mocked(api.sendChatMessage).mockRejectedValue(new Error('server unavailable'))

    const { result } = renderHook(() => useChatActions(useChat(room).sendMessage))
    await act(async () => {
      await result.current.sendChat('hello')
    })

    expect(useChatStore.getState().messages).toHaveLength(1)
    expect(useChatStore.getState().messages[0].not_persisted).toBe(true)
  })

  it('does not call the persist endpoint without an active room session', async () => {
    const { room, sendChatMessage } = makeRoom()
    sendChatMessage.mockResolvedValue(undefined)

    const { result } = renderHook(() => useChatActions(useChat(room).sendMessage))
    await act(async () => {
      await result.current.sendChat('hello')
    })

    expect(api.sendChatMessage).not.toHaveBeenCalled()
    expect(useChatStore.getState().messages).toHaveLength(1)
    expect(useChatStore.getState().messages[0].not_persisted).toBe(true)
  })
})

describe('live delivery and independent persistence', () => {
  it('marks only the requested live send for speech and skips local playback', async () => {
    const { room, sendChatMessage } = makeRoom()
    const { result } = renderHook(() => useChatActions(useChat(room).sendMessage))
    await act(async () => {
      await result.current.sendChat('Привет', true)
      await result.current.sendChat('Текст', false)
    })
    expect(sendChatMessage.mock.calls).toMatchObject([
      ['Привет', { topic: 'corvoicer.chat.v2', attributes: { tts: '1' } }],
      ['Текст', { topic: 'corvoicer.chat.v2', attributes: { tts: '0' } }],
    ])
    expect(requestSpeech).not.toHaveBeenCalled()
  })

  it.each([true, false])(
    'merges replayed pages, late live data and duplicates, history first = %s',
    async (first) => {
      const { room } = makeRoom()
      const author = { identity: 'participant-2', name: 'Bob' }
      const id = crypto.randomUUID()
      const page = [{ ...historyMessage(id, 'hello'), message_id: 'persisted' }]
      const receive = vi.fn()
      Object.assign(room, {
        remoteParticipants: new Map([[author.identity, author]]),
        registerTextStreamHandler: receive,
      })
      renderHook(() => useChat(room))
      const history = () => useChatStore.getState().loadMessages(page)
      const packet = () =>
        receive.mock.calls[0][1](
          {
            info: { attributes: { tts: '1', client_message_id: id } },
            async *[Symbol.asyncIterator]() {
              yield 'hel'
              yield 'lo'
            },
          },
          author
        )
      vi.mocked(requestSpeech).mockReturnValue(true)
      vi.mocked(playChatSound).mockClear()
      await act(async () => {
        if (first) history()
        expect(requestSpeech).not.toHaveBeenCalled()
        await packet()
        history()
        await packet()
        history()
      })
      expect(useChatStore.getState().messages).toMatchObject([
        { message_id: 'persisted', client_message_id: id, incoming: true, requested: true },
      ])
      expect(requestSpeech).toHaveBeenCalledOnce()
      expect(playChatSound).not.toHaveBeenCalled()
    }
  )
  it('retries the failed leg alone and reuses the same id after both failures', async () => {
    const { room, sendChatMessage } = makeRoom()
    useRoomStore.getState().setRoomInfo('room-1', 'participant-1', 'owner')
    sendChatMessage.mockRejectedValueOnce(new Error())
    vi.mocked(api.sendChatMessage)
      .mockRejectedValueOnce(new Error())
      .mockResolvedValueOnce({ message_id: 'saved', persisted_at: 'time' })
    const { result } = renderHook(() => useChatActions(useChat(room).sendMessage))
    const current = () => useChatStore.getState().messages[0]
    await act(async () => result.current.sendChat('hello', true))
    const id = current().client_message_id
    expect(current()).toMatchObject({ delivery: 'failed', storage: 'failed' })
    await act(async () => result.current.retry(current(), 'storage'))
    expect(sendChatMessage).toHaveBeenCalledOnce()
    expect(current()).toMatchObject({ storage: 'done', delivery: 'failed', message_id: 'saved' })
    await act(async () => result.current.retry(current(), 'delivery'))
    expect(sendChatMessage.mock.calls[1]).toEqual(sendChatMessage.mock.calls[0])
    expect(api.sendChatMessage).toHaveBeenCalledTimes(2)
    expect(api.sendChatMessage).toHaveBeenLastCalledWith('room-1', 'participant-1', id, 'hello', {})
    expect(useChatStore.getState().messages).toMatchObject([
      { message_id: 'saved', delivery: 'done', storage: 'done' },
    ])
  })
  it('keeps new live messages on a stale response and silently refreshes on reconnect', async () => {
    const { room } = makeRoom()
    useRoomStore.getState().setRoomInfo('room-1', 'participant-1', 'owner')
    const fresh = historyMessage('fresh', 'live')
    useChatStore.getState().receive(fresh)
    vi.mocked(api.getChatHistory)
      .mockResolvedValueOnce({ messages: [historyMessage('old', 'first')] })
      .mockResolvedValueOnce({ messages: [historyMessage('last', 'offline'), fresh] })
    renderHook(() => useChat(room))
    await act(async () => useRoomStore.getState().setLiveConnected(true))
    act(() => useRoomStore.getState().setReconnecting(true))
    await act(async () => useRoomStore.getState().setReconnecting(false))
    expect(useChatStore.getState().messages.map((m) => m.text)).toEqual(['first', 'live', 'offline'])
    expect(requestSpeech).not.toHaveBeenCalled()
  })
})
