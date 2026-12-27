import { useEffect, useCallback, useRef, useState } from 'react'
import { Room, RoomEvent, ConnectionState, type ChatMessage as LKChatMessage } from 'livekit-client'
import type { RemoteParticipant, LocalParticipant } from 'livekit-client'
import { useChatStore } from '../stores/chatStore'
import { useListening } from '../stores/listening'
import { useRoomStore } from '../stores/roomStore'
import { api } from '../services/api'
import type { ChatMessage } from '../types'
import { STREAM_IDENTITY_PREFIX } from '../types'
import { chatLimit, lengthOf, visibleText, speakable } from '../utils/chatText'
import { requestSpeech } from '../services/speech'
import type { References } from './useChatActions'
import { playMentionSound, playChatSound } from '../utils/sounds'

export const chatTopic = 'corvoicer.chat.v2'
const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i

// A full page means there may be older messages.
export const HISTORY_PAGE_LIMIT = 100

export function useChat(room: Room | null) {
  const addMessage = useChatStore((s) => s.addMessage)
  const loadMessages = useChatStore((s) => s.loadMessages)
  const prependMessages = useChatStore((s) => s.prependMessages)
  const sessionId = useRoomStore((s) => s.participantId)
  const fetching = useRef<string | null>(null)
  const [historyFailed, setHistoryFailed] = useState<'latest' | 'older' | null>(null)
  const live = useRoomStore((s) => s.liveConnected && !s.reconnecting)
  const wasLive = useRef(false)
  const loadingOlderRef = useRef<string | null>(null)
  const [announced, setAnnounced] = useState<ChatMessage | null>(null)
  const announcement = useChatStore((s) => {
    if (!announced) return ''
    const row = s.messages.find(
      (m) => m.author_id === announced.author_id && m.client_message_id === announced.client_message_id
    )
    if (!row || row.deleted || row.edited) return ''
    return [visibleText(announced.display_name || ''), visibleText(announced.text)].filter(Boolean).join(' · ')
  })
  const [loadingHistory, setLoadingHistory] = useState(false)
  const [loadingOlder, setLoadingOlder] = useState(false)

  useEffect(() => {
    if (!room) return
    let disposed = false
    // A data stream can beat the SFU participant update just after join.
    // Buffer a bounded number of completed messages, never trust sender fields.
    const pending = new Set<() => void>()
    const resolveAuthor = (identity: string) =>
      new Promise<RemoteParticipant | undefined>((resolve) => {
        const known = room.remoteParticipants.get(identity)
        if (known || pending.size >= 32) return resolve(known)
        const connected = (p: RemoteParticipant) => {
          if (p.identity === identity) finish()
        }
        const finish = () => {
          clearTimeout(timeout)
          pending.delete(finish)
          room.off(RoomEvent.ParticipantConnected, connected)
          resolve(room.remoteParticipants.get(identity))
        }
        const timeout = setTimeout(finish, 5000)
        pending.add(finish)
        room.on(RoomEvent.ParticipantConnected, connected)
      })
    let epoch = 0
    const invalidate = () => {
      epoch++
      pending.forEach((finish) => finish())
    }
    room.on(RoomEvent.SignalReconnecting, invalidate)
    room.on(RoomEvent.Reconnecting, invalidate)
    room.on(RoomEvent.Disconnected, invalidate)
    const accept = (
      id: string,
      text: string,
      author: RemoteParticipant | LocalParticipant,
      requested: boolean,
      timestamp: number,
      received = performance.now(),
      refs?: References
    ) => {
      if (
        disposed ||
        author.identity === room.localParticipant.identity ||
        author.identity.startsWith(STREAM_IDENTITY_PREFIX) ||
        !text.trim() ||
        lengthOf(text) > chatLimit ||
        useRoomStore.getState().reconnecting
      )
        return
      const msg: ChatMessage = {
        message_id: id,
        client_message_id: id,
        author_id: author.identity,
        ...refs,
        display_name: author.name || undefined,
        text,
        created_at: new Date(timestamp).toISOString(),
      }
      const marked = requested && speakable(text)
      if (!useChatStore.getState().receive({ ...msg, requested: marked })) return
      setAnnounced(msg)
      if (!marked || !requestSpeech(msg, false, received)) {
        if (msg.mention_id === room.localParticipant.identity) playMentionSound()
        else playChatSound()
      }
      useChatStore.setState((s) => ({ typing: s.typing.filter((id) => id !== msg.author_id) }))
    }

    // One outgoing transport. Keep old ChatMessage packets readable as text only.
    const legacy = (msg: LKChatMessage, author?: RemoteParticipant | LocalParticipant) => {
      if (author && msg.id && Number.isFinite(new Date(msg.timestamp).getTime()))
        accept(msg.id, msg.message, author, false, msg.timestamp)
    }
    room.on(RoomEvent.ChatMessage, legacy)
    room.registerTextStreamHandler(chatTopic, async (reader, source) => {
      const attrs = reader.info.attributes
      const id = attrs?.client_message_id
      const received = performance.now()
      const generation = epoch
      if (!id || !uuid.test(id) || (attrs.tts !== '0' && attrs.tts !== '1')) return
      try {
        let text = ''
        for await (const chunk of reader) {
          text += chunk
          if (disposed || text.length > chatLimit * 2) return
        }
        if (disposed || epoch !== generation) return
        const author = await resolveAuthor(source.identity)
        if (author && epoch === generation && room.remoteParticipants.get(source.identity) === author)
          accept(id, text, author, attrs.tts === '1', Date.now(), received, {
            mention_id: attrs.mention_id?.slice(0, 64),
            reply_to: attrs.reply_to?.slice(0, 64),
          })
      } catch {
        // Interrupted streams have no complete message and must never be spoken.
      }
    })
    return () => {
      disposed = true
      invalidate()
      room.off(RoomEvent.SignalReconnecting, invalidate)
      room.off(RoomEvent.Reconnecting, invalidate)
      room.off(RoomEvent.Disconnected, invalidate)
      room.off(RoomEvent.ChatMessage, legacy)
      room.unregisterTextStreamHandler(chatTopic)
      setAnnounced(null)
    }
  }, [room])

  const loadHistory = useCallback(
    async (refresh = false) => {
      if (!refresh && useChatStore.getState().historyLoaded) return
      const roomId = useRoomStore.getState().roomId
      if (!roomId || !sessionId || fetching.current === roomId) return
      fetching.current = roomId
      setHistoryFailed(null)
      setLoadingHistory(true)
      try {
        const result = await api.getChatHistory(roomId, { limit: HISTORY_PAGE_LIMIT }, sessionId)
        if (useRoomStore.getState().participantId !== sessionId || useRoomStore.getState().roomId !== roomId) return
        const page = result.messages || []
        useChatStore.getState().apply(result, 'initial')
        loadMessages(page, result.more ?? page.length === HISTORY_PAGE_LIMIT)
      } catch {
        if (useRoomStore.getState().participantId === sessionId) setHistoryFailed('latest')
      } finally {
        if (fetching.current === roomId) {
          fetching.current = null
          setLoadingHistory(false)
        }
      }
    },
    [sessionId, loadMessages]
  )

  useEffect(() => {
    // Restore missed text silently after both SDK reconnect and session rejoin.
    if (live) {
      void loadHistory(wasLive.current)
      wasLive.current = true
    }
    if (!sessionId) {
      wasLive.current = false
      fetching.current = null
      loadingOlderRef.current = null
      setLoadingHistory(false)
      setLoadingOlder(false)
      setHistoryFailed(null)
    }
  }, [live, sessionId, loadHistory])

  // loadOlder fetches the page preceding the oldest rendered message. The
  // cursor is that message's server id; optimistic (not_persisted) messages
  // carry a client id and are skipped. Concurrent and exhausted requests are
  // no-ops.
  const loadOlder = useCallback(async () => {
    const state = useChatStore.getState()
    if (!state.historyLoaded || !state.hasMoreHistory) return
    const cursor = state.messages.find((m) => !m.not_persisted)?.message_id
    if (!cursor) return
    const roomId = useRoomStore.getState().roomId
    if (!roomId || !sessionId || loadingOlderRef.current === roomId) return

    setHistoryFailed(null)
    loadingOlderRef.current = roomId
    setLoadingOlder(true)
    try {
      const result = await api.getChatHistory(roomId, { limit: HISTORY_PAGE_LIMIT, before: cursor }, sessionId)
      if (useRoomStore.getState().participantId !== sessionId || useRoomStore.getState().roomId !== roomId) return
      const page = result.messages || []
      prependMessages(page, result.more ?? page.length === HISTORY_PAGE_LIMIT)
    } catch {
      if (useRoomStore.getState().participantId === sessionId) setHistoryFailed('older')
    } finally {
      if (loadingOlderRef.current === roomId) {
        loadingOlderRef.current = null
        setLoadingOlder(false)
      }
    }
  }, [sessionId, prependMessages])

  const sendMessage = useCallback(
    async (
      text: string,
      requested = false,
      id: string = crypto.randomUUID(),
      refs?: References
    ): Promise<string> => {
      if (!room || !text.trim() || lengthOf(text) > chatLimit || (requested && !speakable(text))) return ''
      requested = requested && !useListening.getState().ownerMuted
      const author = room.localParticipant
      const msg: ChatMessage = {
        message_id: id,
        client_message_id: id,
        author_id: author.identity,
        ...refs,
        display_name: author.name || undefined,
        text,
        created_at: new Date().toISOString(),
        not_persisted: true,
      }
      const { patch } = useChatStore.getState()
      addMessage({ ...msg, requested, delivery: 'pending' })
      patch(msg, { delivery: 'pending', requested })
      if (room.state && room.state !== ConnectionState.Connected) {
        patch(msg, { delivery: 'failed' })
        return id
      }
      try {
        await author.sendText(text, {
          topic: chatTopic,
          attributes: {
            client_message_id: id,
            tts: requested ? '1' : '0',
            ...(refs?.reply_to ? { reply_to: refs.reply_to } : {}),
            ...(refs?.mention_id ? { mention_id: refs.mention_id } : {}),
          },
        })
        patch(msg, { delivery: 'done' })
      } catch {
        patch(msg, { delivery: 'failed' })
      }
      return id
    },
    [room, addMessage]
  )

  return {
    announcement,
    sendMessage,
    loadHistory,
    loadingHistory,
    loadOlder,
    loadingOlder,
    retryHistory: historyFailed === 'older' ? loadOlder : historyFailed ? () => loadHistory(true) : undefined,
  }
}
