import { useCallback } from 'react'
import { useRoomStore } from '../stores/roomStore'
import { useChatStore } from '../stores/chatStore'
import { api } from '../services/api'
import { logger } from '../utils/logger'

// useChatActions sends a chat message over LiveKit (via sendMessage) and then
// persists it through the REST API, marking the optimistic message persisted.
export function useChatActions(sendMessage: (text: string) => Promise<string>) {
  const roomId = useRoomStore((s) => s.roomId)
  const participantId = useRoomStore((s) => s.participantId)

  const handleSendChat = useCallback(async (text: string) => {
    const clientMsgId = await sendMessage(text)
    if (!clientMsgId) return
    try {
      if (roomId && participantId) {
        await api.sendChatMessage(roomId, participantId, clientMsgId, text)
        useChatStore.getState().markPersisted(clientMsgId)
      }
    } catch (err) {
      logger.error('Persist chat failed:', err)
    }
  }, [roomId, participantId, sendMessage])

  return { sendChat: handleSendChat }
}
