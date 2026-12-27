// The probe bundles this entry point relative to web/ with esbuild.
import { useChatStore as store } from './src/stores/chatStore'
import { useRoomStore as rooms } from './src/stores/roomStore'
import { useChat } from './src/hooks/useChat'
import { useChatActions } from './src/hooks/useChatActions'
import { api } from './src/services/api'
import { createElement } from 'react'
import { createRoot } from 'react-dom/client'
function Fixture() {
  const chat = useChat(window.r)
  const { sendChat } = useChatActions(chat.sendMessage)
  Object.assign(window, { chat, sendChat })
  return null
}
Object.assign(window, {
  api,
  store,
  start() {
    rooms.setState({ roomId: u.room_id, participantId: u.owner_session_id ?? u.participant_session_id })
    const el = document.createElement('div')
    document.body.append(el)
    createRoot(el).render(createElement(Fixture))
  },
})
