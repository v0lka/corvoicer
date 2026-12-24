import { useEffect, useRef, useState } from 'react'
import type { Dispatch, SetStateAction } from 'react'
import { loadSessionFromStorage, useRoomStore } from '../stores/roomStore'
import { useStreamStore } from '../stores/streamStore'
import { api } from '../services/api'
import { logger } from '../utils/logger'

export interface LiveKitParams {
  url: string
  token: string
  room_id: string
}

// useSessionRestore re-joins the participant session persisted in localStorage
// on mount (page refresh/reload), restoring room and stream state.
export function useSessionRestore(
  setLkParams: Dispatch<SetStateAction<LiveKitParams | null>>,
  setDisplayName: (value: string) => void,
) {
  const setRoomState = useRoomStore((s) => s.setState)
  const setRoomInfo = useRoomStore((s) => s.setRoomInfo)
  const resetRoom = useRoomStore((s) => s.reset)
  const setStreamState = useStreamStore((s) => s.setState)
  const setStreamSessionId = useStreamStore((s) => s.setStreamSessionId)
  const setWhipInfo = useStreamStore((s) => s.setWhipInfo)
  const [isRestoringSession, setIsRestoringSession] = useState(false)
  const restoredSessionRef = useRef(false)

  // Restore session from localStorage on mount (page refresh/reload)
  useEffect(() => {
    if (restoredSessionRef.current) return
    restoredSessionRef.current = true

    const storedSession = loadSessionFromStorage()
    if (!storedSession) return

    setIsRestoringSession(true)
    setRoomState('CONNECTING')
    // Attempt to rejoin with stored participant session
    api.rejoinRoom(storedSession.participantId)
      .then((result) => {
        setRoomInfo(result.room_id, result.participant_session_id, result.role as 'owner' | 'member', storedSession.inviteToken || undefined)
        setDisplayName(result.display_name)
        setLkParams({ url: result.livekit_url, token: result.livekit_token, room_id: result.room_id })

        // If user is the broadcaster of an active stream, restore stream state
        if (result.active_stream) {
          setStreamSessionId(result.active_stream.stream_session_id)
          // Restore WHIP info from storage if available
          if (storedSession.whipInfo) {
            setWhipInfo(storedSession.whipInfo)
          }
          // Map server state to client stream state
          const serverState = result.active_stream.state
          if (serverState === 'starting' || serverState === 'active') {
            // Stream is live - show appropriate state
            setStreamState('LIVE')
          } else {
            setStreamState('IDLE')
          }
        }

        setRoomState('CONNECTED')
      })
      .catch((err) => {
        logger.error('Failed to restore session:', err)
        // Clear invalid session
        resetRoom()
      })
      .finally(() => {
        setIsRestoringSession(false)
      })
  }, [setRoomState, setRoomInfo, setDisplayName, resetRoom, setStreamSessionId, setStreamState, setWhipInfo, setLkParams])

  return { isRestoringSession }
}
