import { useCallback } from 'react'

import { useRoomStore } from '../stores/roomStore'
import { useChatStore, type ChatEntry } from '../stores/chatStore'
import { api } from '../services/api'
import { chatLimit, lengthOf, speakable } from '../utils/chatText'

export type References = Pick<ChatEntry, 'reply_to' | 'mention_id' | 'quote'>
type Send = (text: string, requested?: boolean, id?: string, refs?: References) => Promise<string>

export function useChatActions(sendMessage: Send, changed?: () => void) {
  const persist = useCallback(
    async (msg: ChatEntry) => {
      const { roomId, participantId } = useRoomStore.getState()
      if (!roomId || !participantId || !msg.delivery || msg.edited || msg.deleted) return
      const { patch } = useChatStore.getState()
      patch(msg, { storage: 'pending' })
      try {
        const result = await api.sendChatMessage(roomId, participantId, msg.client_message_id, msg.text, {
          reply_to: msg.reply_to,
          mention_id: msg.mention_id,
        })
        if (useRoomStore.getState().participantId !== participantId) return
        changed?.()
        patch(msg, {
          message_id: result.message_id,
          created_at: result.persisted_at,
          not_persisted: false,
          storage: 'done',
        })
      } catch {
        const row = useChatStore
          .getState()
          .messages.find((m) => m.client_message_id === msg.client_message_id && m.author_id === msg.author_id)
        if (row?.not_persisted) patch(msg, { storage: 'failed' })
      }
    },
    [changed]
  )

  const sendChat = useCallback(
    async (text: string, requested = false, refs?: References) => {
      if (!text.trim() || lengthOf(text) > chatLimit || (requested && !speakable(text))) return
      const id = crypto.randomUUID()
      // sendMessage creates the optimistic row synchronously. A stalled transport
      // must not delay the other one.
      const live = sendMessage(text, requested, id, refs)
      const row = useChatStore.getState().messages.find((m) => m.client_message_id === id && m.delivery)
      await Promise.all([live, row && persist(row)])
    },
    [sendMessage, persist]
  )

  const retry = useCallback(
    (msg: ChatEntry, which: 'delivery' | 'storage') => {
      if (
        !msg.delivery ||
        msg.edited ||
        msg.deleted ||
        !useChatStore.getState().messages.includes(msg) ||
        msg[which] !== 'failed'
      )
        return
      if (which === 'storage') void persist(msg)
      else
        void sendMessage(msg.text, msg.requested, msg.client_message_id, {
          mention_id: msg.mention_id,
          reply_to: msg.reply_to,
          quote: msg.quote,
        })
    },
    [sendMessage, persist]
  )
  return { sendChat, retry }
}
