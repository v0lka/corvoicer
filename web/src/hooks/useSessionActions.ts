import { useCallback, useState } from 'react'
import type { Dispatch, SetStateAction } from 'react'
import type { LiveKitParams } from '../types'
import { useRoomStore } from '../stores/roomStore'
import { useStreamStore } from '../stores/streamStore'
import { useChatStore } from '../stores/chatStore'
import { api } from '../services/api'
import { logger } from '../utils/logger'

// errorMessage extracts the API failure text so the landing screen can show it
// to the user in the format "<Action> failed: <server message>".
function errorMessage(err: unknown): string {
  return err instanceof Error && err.message ? err.message : 'Something went wrong'
}

// useSessionActions owns the landing form state and the room session
// transitions: create, join, admin unlock, leave and invite copy.
export function useSessionActions(setLkParams: Dispatch<SetStateAction<LiveKitParams | null>>) {
  const roomId = useRoomStore((s) => s.roomId)
  const participantId = useRoomStore((s) => s.participantId)
  const role = useRoomStore((s) => s.role)
  const storedInviteToken = useRoomStore((s) => s.inviteToken)
  const setRoomState = useRoomStore((s) => s.setState)
  const setRoomInfo = useRoomStore((s) => s.setRoomInfo)
  const resetRoom = useRoomStore((s) => s.reset)
  const streamState = useStreamStore((s) => s.state)
  const streamSessionId = useStreamStore((s) => s.streamSessionId)
  const setStreamState = useStreamStore((s) => s.setState)
  const setStreamSessionId = useStreamStore((s) => s.setStreamSessionId)
  const resetStream = useStreamStore((s) => s.reset)
  const resetChat = useChatStore((s) => s.reset)

  const [displayName, setDisplayName] = useState('')
  const [inviteToken, setInviteToken] = useState('')
  const [showJoin, setShowJoin] = useState(false)
  const [adminToken, setAdminTokenValue] = useState('')
  const [adminUnlocked, setAdminUnlocked] = useState(false)
  const [showAdminInput, setShowAdminInput] = useState(false)
  const [adminError, setAdminError] = useState('')
  const [sessionError, setSessionError] = useState('')
  const [copied, setCopied] = useState(false)

  // Typing the admin token always clears the previous validation error.
  const setAdminToken = useCallback((value: string) => {
    setAdminTokenValue(value)
    setAdminError('')
  }, [])

  const handleCreate = useCallback(async () => {
    if (!displayName.trim() || !adminToken) return
    setSessionError('')
    try {
      setRoomState('CONNECTING')
      const result = await api.createRoom(displayName, adminToken)
      setRoomInfo(result.room_id, result.owner_session_id, 'owner', result.invite_token)
      setLkParams({ url: result.livekit_url, token: result.livekit_token, room_id: result.room_id })
      setRoomState('CONNECTED')
    } catch (err) {
      logger.error('Create room failed:', err)
      setSessionError(errorMessage(err))
      setRoomState('NOT_CONNECTED')
    }
  }, [displayName, adminToken, setRoomInfo, setRoomState, setLkParams])

  const handleJoin = useCallback(async () => {
    if (!inviteToken.trim() || !displayName.trim()) return
    setSessionError('')
    try {
      setRoomState('CONNECTING')
      const result = await api.joinRoom(inviteToken, displayName)
      setRoomInfo(result.room_id, result.participant_session_id, result.role as 'owner' | 'member')
      setLkParams({ url: result.livekit_url, token: result.livekit_token, room_id: result.room_id })

      // If there's an active stream in the room, set the stream state accordingly
      if (result.active_stream) {
        setStreamSessionId(result.active_stream.stream_session_id)
        const serverState = result.active_stream.state
        if (serverState === 'starting' || serverState === 'active') {
          setStreamState('LIVE')
        } else {
          setStreamState('IDLE')
        }
      }

      setRoomState('CONNECTED')
    } catch (err) {
      logger.error('Join room failed:', err)
      setSessionError(errorMessage(err))
      setRoomState('NOT_CONNECTED')
    }
  }, [inviteToken, displayName, setRoomInfo, setRoomState, setStreamSessionId, setStreamState, setLkParams])

  const handleUnlockAdmin = useCallback(async () => {
    if (!adminToken.trim()) return
    setAdminError('')
    try {
      const result = await api.validateAdminToken(adminToken)
      if (result.valid) {
        setAdminUnlocked(true)
      } else {
        setAdminError('Invalid admin token')
      }
    } catch (err) {
      logger.error('Validate admin token failed:', err)
      setAdminError('Validation failed')
    }
  }, [adminToken])

  const handleLeave = useCallback(async () => {
    try {
      if (roomId && participantId) {
        // Only the room owner can be the stream broadcaster (enforced by
        // StreamService.StartStream), so only the owner stops the stream on
        // leave; viewers must not call stopStream (the server answers
        // 403 NOT_BROADCASTER). Stopping first ends the stream for everyone.
        if (role === 'owner' && streamSessionId && (streamState === 'LIVE' || streamState === 'AWAITING_STREAM')) {
          try {
            setStreamState('STOPPING')
            await api.stopStream(roomId, participantId, streamSessionId)
          } catch (err) {
            logger.error('Stop stream on leave failed:', err)
          }
        }
        await api.leaveRoom(roomId, participantId)
      }
    } catch (err) {
      logger.error('Leave room failed:', err)
    }
    setLkParams(null)
    resetRoom()
    resetChat()
    resetStream()
  }, [roomId, participantId, role, streamSessionId, streamState, setStreamState, setLkParams, resetRoom, resetChat, resetStream])

  const handleCopyInvite = useCallback(async () => {
    if (!storedInviteToken) return
    try {
      if (!navigator.clipboard) {
        throw new Error('Clipboard API is unavailable')
      }
      await navigator.clipboard.writeText(storedInviteToken)
      setCopied(true)
      setTimeout(() => setCopied(false), 2000)
    } catch (err) {
      // Copying can fail in non-secure contexts (http:// on a LAN IP) or when
      // the clipboard permission is denied; report it instead of leaving an
      // unhandled rejection.
      logger.warn('Copy invite failed:', err)
    }
  }, [storedInviteToken])

  return {
    displayName,
    setDisplayName,
    inviteToken,
    setInviteToken,
    showJoin,
    setShowJoin,
    adminToken,
    setAdminToken,
    adminUnlocked,
    showAdminInput,
    setShowAdminInput,
    adminError,
    sessionError,
    createRoom: handleCreate,
    joinRoom: handleJoin,
    unlockAdmin: handleUnlockAdmin,
    leaveRoom: handleLeave,
    copyInvite: handleCopyInvite,
    copied,
  }
}
