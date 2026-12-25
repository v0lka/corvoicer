import { useCallback, useEffect, useRef, useState } from 'react'
import type { Dispatch, SetStateAction } from 'react'
import type { LiveKitParams } from '../types'
import { useRoomStore } from '../stores/roomStore'
import { useStreamStore } from '../stores/streamStore'
import { useChatStore } from '../stores/chatStore'
import { api, ApiError } from '../services/api'
import { logger } from '../utils/logger'
import { buildInviteLink, parseInviteTokenFromLocation } from '../utils/inviteLink'

// Auto-rejoin tuning: a single unrecoverable LiveKit disconnect triggers at
// most REJOIN_MAX_ATTEMPTS calls to POST /api/v1/rooms/rejoin, waiting
// REJOIN_BACKOFF_MS[i] before retry i+1. Backoff grows 1s -> 2s -> 4s.
export const REJOIN_MAX_ATTEMPTS = 3
export const REJOIN_BACKOFF_MS = [1000, 2000, 4000] as const
// REJOIN_FAILED_MESSAGE is shown on the landing screen when every auto-rejoin
// attempt failed for a retryable reason (network/5xx).
export const REJOIN_FAILED_MESSAGE = 'Connection lost: could not rejoin the room'

// Landing-screen notices for a server-side removal. The removal reason alone
// cannot distinguish a kick from a room close (both arrive as
// PARTICIPANT_REMOVED — see specs/domains/participants/moderation.md), so
// handleRemoved shows the neutral notice immediately and refines it with a
// one-shot diagnostic rejoin: 403 PARTICIPANT_KICKED means the owner kicked
// this session, 410 ROOM_UNAVAILABLE means the room was closed, 410
// ROOM_EXPIRED / 404 mean the room or session is gone, and any other answer
// keeps the neutral notice.
export const REMOVED_NEUTRAL_NOTICE = 'You have been disconnected from the room'
export const REMOVED_KICKED_NOTICE = 'You have been removed from the room by the owner'
export const REMOVED_CLOSED_NOTICE = 'The room was closed by the owner'
export const REMOVED_UNAVAILABLE_NOTICE = 'The room is no longer available'

// TERMINAL_REJOIN_STATUSES are the /rooms/rejoin answers that retrying cannot
// fix: the room is gone, closed or expired (404/410), the session was kicked
// (403), the room is full (409) or the request is malformed (400). Transport
// failures and 5xx answers are retryable.
const TERMINAL_REJOIN_STATUSES = [400, 403, 404, 409, 410]

// isTerminalRejoinError reports whether a rejoin failure is final: such an
// error resets the client to the landing screen instead of retrying.
export function isTerminalRejoinError(err: unknown): boolean {
  return err instanceof ApiError && TERMINAL_REJOIN_STATUSES.includes(err.status)
}

// wait resolves after ms milliseconds; used for the rejoin backoff.
function wait(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

// REJOIN_CONNECT_TIMEOUT_MS bounds how long the auto-rejoin loop waits for
// the LiveKit connection to actually establish after /rooms/rejoin returned
// fresh params. The rejoin endpoint never touches LiveKit, so without this
// wait a connect failure (LiveKit still unreachable while the Control API is
// healthy) would leave the UI in an optimistic CONNECTED + "Reconnecting..."
// state with no way back to the landing screen.
export const REJOIN_CONNECT_TIMEOUT_MS = 10000

// waitForLiveConnected resolves true when the room store's liveConnected flag
// turns true (useLiveKitRoom sets it once room.connect resolves) and false
// when timeoutMs elapse first. Resolving false lets the auto-rejoin loop
// count the attempt as failed and retry the whole rejoin+connect cycle with
// fresh params.
function waitForLiveConnected(timeoutMs: number): Promise<boolean> {
  if (useRoomStore.getState().liveConnected) return Promise.resolve(true)
  return new Promise((resolve) => {
    let settled = false
    const finish = (connected: boolean) => {
      if (settled) return
      settled = true
      unsubscribe()
      clearTimeout(timer)
      resolve(connected)
    }
    const unsubscribe = useRoomStore.subscribe((state) => {
      if (state.liveConnected) finish(true)
    })
    const timer = setTimeout(() => finish(false), timeoutMs)
  })
}

// errorMessage extracts the API failure text so the landing screen can show it
// to the user in the format "<Action> failed: <server message>".
function errorMessage(err: unknown): string {
  return err instanceof Error && err.message ? err.message : 'Something went wrong'
}

// useSessionActions owns the landing form state and the room session
// transitions: create, join, admin unlock, leave, close and invite copy.
export function useSessionActions(setLkParams: Dispatch<SetStateAction<LiveKitParams | null>>) {
  const roomId = useRoomStore((s) => s.roomId)
  const participantId = useRoomStore((s) => s.participantId)
  const role = useRoomStore((s) => s.role)
  const storedInviteToken = useRoomStore((s) => s.inviteToken)
  const setRoomState = useRoomStore((s) => s.setState)
  const setRoomInfo = useRoomStore((s) => s.setRoomInfo)
  const setReconnecting = useRoomStore((s) => s.setReconnecting)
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
  // notice carries informational landing-screen messages (e.g. "the room was
  // closed by the owner") that are not failures of the user's own action.
  const [notice, setNotice] = useState('')
  const [copied, setCopied] = useState(false)
  const [copiedLink, setCopiedLink] = useState(false)
  // rejoinRunRef is a generation counter: bumping it cancels an in-flight
  // auto-rejoin loop (explicit leave, server-side removal, unmount).
  const rejoinRunRef = useRef(0)

  useEffect(() => {
    return () => {
      rejoinRunRef.current += 1
    }
  }, [])

  // An invite link (?token= in the query or #token= in the fragment) prefills
  // the invite token and opens the join section on mount; the token is then
  // stripped from the address bar by parseInviteTokenFromLocation.
  useEffect(() => {
    const token = parseInviteTokenFromLocation()
    if (!token) return
    setInviteToken(token)
    setShowJoin(true)
  }, [])

  // Typing the admin token always clears the previous validation error.
  const setAdminToken = useCallback((value: string) => {
    setAdminTokenValue(value)
    setAdminError('')
  }, [])

  const handleCreate = useCallback(async () => {
    if (!displayName.trim() || !adminToken) return
    setSessionError('')
    setNotice('')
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
    setNotice('')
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
    // Any pending auto-rejoin must not fight an explicit leave.
    rejoinRunRef.current += 1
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

  // handleCopyInviteLink copies a full shareable link
  // (${origin}${pathname}?token=<url-encoded raw token>).
  const handleCopyInviteLink = useCallback(async () => {
    if (!storedInviteToken) return
    try {
      if (!navigator.clipboard) {
        throw new Error('Clipboard API is unavailable')
      }
      const link = buildInviteLink(storedInviteToken, window.location.origin, window.location.pathname)
      await navigator.clipboard.writeText(link)
      setCopiedLink(true)
      setTimeout(() => setCopiedLink(false), 2000)
    } catch (err) {
      // Same failure modes as copying the raw token (non-secure context,
      // denied permission); report instead of leaving a rejection unhandled.
      logger.warn('Copy invite link failed:', err)
    }
  }, [storedInviteToken])

  // handleCloseRoom asks the server to shut the room down. The server ends
  // the active stream, removes every participant from LiveKit (the owner
  // included) and flips the room status; the local reset happens when our
  // own LiveKit connection is removed (onRemoved), so no store is touched
  // here on success.
  const handleCloseRoom = useCallback(async () => {
    if (!roomId || !participantId) return
    try {
      await api.closeRoom(roomId, participantId)
    } catch (err) {
      logger.error('Close room failed:', err)
      setSessionError(errorMessage(err))
    }
  }, [roomId, participantId])

  // refineRemovalNotice classifies a removal with a one-shot diagnostic
  // rejoin (see the notice constants above for the message matrix). It never
  // rejects: unknown answers keep the neutral notice. A probe that resolves
  // after the user already re-joined (roomId set again) must not overwrite
  // the new session's landing screen.
  const refineRemovalNotice = useCallback(async (removedParticipantId: string) => {
    try {
      await api.rejoinRoom(removedParticipantId)
      // The server still allows this session back, so the removal was
      // neither a kick nor a room close: the neutral notice stays.
    } catch (err) {
      if (useRoomStore.getState().roomId !== null) return
      if (err instanceof ApiError && err.code === 'PARTICIPANT_KICKED') {
        setNotice(REMOVED_KICKED_NOTICE)
        return
      }
      if (err instanceof ApiError && err.code === 'ROOM_UNAVAILABLE') {
        setNotice(REMOVED_CLOSED_NOTICE)
        return
      }
      if (err instanceof ApiError && (err.code === 'ROOM_EXPIRED' || err.code === 'ROOM_NOT_FOUND' || err.code === 'PARTICIPANT_NOT_FOUND')) {
        setNotice(REMOVED_UNAVAILABLE_NOTICE)
        return
      }
      // Transport failure or an unexpected answer: the neutral notice stays.
    }
  }, [])

  // handleRemoved is the client half of a server-side removal: LiveKit
  // disconnected this client because the owner closed the room or kicked
  // this session. It resets the local session purely client-side — the
  // server already marked the session left — shows the neutral notice
  // immediately and refines it with the diagnostic rejoin probe.
  const handleRemoved = useCallback(async () => {
    rejoinRunRef.current += 1
    // Capture the session id before the reset: the probe identifies the
    // removed session.
    const removedParticipantId = useRoomStore.getState().participantId
    setLkParams(null)
    resetRoom()
    resetChat()
    resetStream()
    setNotice(REMOVED_NEUTRAL_NOTICE)
    if (!removedParticipantId) return
    logger.debug('Removed from room; probing rejoin to refine the landing notice')
    await refineRemovalNotice(removedParticipantId)
  }, [setLkParams, resetRoom, resetChat, resetStream, refineRemovalNotice])

  // resetToLanding clears the session after a failed auto-rejoin and shows
  // the reason on the landing screen.
  const resetToLanding = useCallback((message: string) => {
    rejoinRunRef.current += 1
    setLkParams(null)
    resetRoom()
    resetChat()
    resetStream()
    setNotice('')
    setSessionError(message)
  }, [setLkParams, resetRoom, resetChat, resetStream])

  // handleAutoRejoin restores the LiveKit connection after an unrecoverable
  // disconnect (livekit-client's built-in reconnect gave up, or a reconnect
  // was rejected). One attempt is the full cycle: fetch a fresh JWT via
  // POST /api/v1/rooms/rejoin, hand the params to useLiveKitRoom (which
  // reconnects on its own — no page reload) and wait until the connection
  // actually establishes (the liveConnected flag). A connect failure counts
  // as a failed attempt, so the loop retries instead of leaving an optimistic
  // CONNECTED. Attempts are bounded by REJOIN_MAX_ATTEMPTS with backoff; a
  // terminal API answer (see TERMINAL_REJOIN_STATUSES) or exhausted attempts
  // reset to the landing screen with a message instead of retrying forever.
  const handleAutoRejoin = useCallback(async () => {
    if (!participantId) return
    const run = ++rejoinRunRef.current
    setReconnecting(true)
    for (let attempt = 1; attempt <= REJOIN_MAX_ATTEMPTS; attempt++) {
      try {
        const result = await api.rejoinRoom(participantId)
        if (rejoinRunRef.current !== run) return
        // Adopt the server's view of the active stream (same mapping as the
        // session restore path). Room info is unchanged — the session itself
        // is the same, so setRoomInfo (and its localStorage write) is skipped
        // to keep persisted stream data intact.
        if (result.active_stream) {
          setStreamSessionId(result.active_stream.stream_session_id)
          const serverState = result.active_stream.state
          setStreamState(serverState === 'starting' || serverState === 'active' ? 'LIVE' : 'IDLE')
        }
        setLkParams({ url: result.livekit_url, token: result.livekit_token, room_id: result.room_id })
        setRoomState('CONNECTED')
        // CONNECTED is only final once the transport is up: wait for the
        // connect to resolve or fail (a hung connect is cut by the timeout).
        if (await waitForLiveConnected(REJOIN_CONNECT_TIMEOUT_MS)) {
          return
        }
        logger.warn(`Auto-rejoin attempt ${attempt}/${REJOIN_MAX_ATTEMPTS}: LiveKit connect failed after rejoin`)
      } catch (err) {
        if (rejoinRunRef.current !== run) return
        logger.warn(`Auto-rejoin attempt ${attempt}/${REJOIN_MAX_ATTEMPTS} failed:`, err)
        if (isTerminalRejoinError(err)) {
          resetToLanding(errorMessage(err))
          return
        }
      }
      if (attempt === REJOIN_MAX_ATTEMPTS) {
        resetToLanding(REJOIN_FAILED_MESSAGE)
        return
      }
      await wait(REJOIN_BACKOFF_MS[attempt - 1] ?? REJOIN_BACKOFF_MS[REJOIN_BACKOFF_MS.length - 1])
      if (rejoinRunRef.current !== run) return
    }
  }, [participantId, setReconnecting, setStreamSessionId, setStreamState, setLkParams, setRoomState, resetToLanding])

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
    notice,
    createRoom: handleCreate,
    joinRoom: handleJoin,
    unlockAdmin: handleUnlockAdmin,
    leaveRoom: handleLeave,
    closeRoom: handleCloseRoom,
    handleRemoved,
    handleAutoRejoin,
    copyInvite: handleCopyInvite,
    copied,
    copyInviteLink: handleCopyInviteLink,
    copiedLink,
  }
}
