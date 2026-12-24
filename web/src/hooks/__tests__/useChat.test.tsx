import { act, renderHook, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Room } from 'livekit-client'
import type { ChatMessage, SendMessageResult } from '../../types'
import { api } from '../../services/api'
import { useChatStore } from '../../stores/chatStore'
import { useRoomStore } from '../../stores/roomStore'
import { useChat } from '../useChat'
import { useChatActions } from '../useChatActions'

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
      sendChatMessage,
    },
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
  participant_session_id: 'participant-2',
  client_message_id: id,
  text,
  created_at: '2026-01-01T00:00:00.000Z',
  display_name: 'Bob',
})

beforeEach(() => {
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
      }),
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
      participant_session_id: 'participant-1',
      display_name: 'Alice',
      not_persisted: true,
    })
    expect(optimistic[0].client_message_id).toBe(optimistic[0].message_id)

    await act(async () => {
      resolveSend()
      await pending
    })

    expect(sendChatMessage).toHaveBeenCalledWith('hello')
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
        { identity: 'participant-2', name: 'Bob' },
      )
    })

    expect(useChatStore.getState().messages).toEqual([
      {
        message_id: 'lk-1',
        participant_session_id: 'participant-2',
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
        { identity: 'participant-1', name: 'Alice' },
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

    expect(api.getChatHistory).toHaveBeenCalledWith('room-1')
    expect(useChatStore.getState().messages.map((m) => m.message_id)).toEqual(['m1', 'm2'])
    expect(useChatStore.getState().historyLoaded).toBe(true)

    await act(async () => {
      await result.current.loadHistory()
    })

    expect(api.getChatHistory).toHaveBeenCalledTimes(1)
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
      }),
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
    )

    await act(async () => {
      resolveApi({ message_id: 'server-1', persisted_at: '2026-01-01T00:00:00Z' })
      await pending
    })

    const persisted = useChatStore.getState().messages[0]
    expect(persisted.not_persisted).toBe(false)
    expect(persisted.message_id).toBe(optimistic[0].client_message_id)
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
