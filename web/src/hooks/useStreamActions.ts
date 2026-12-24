import { useCallback } from 'react'
import { useRoomStore } from '../stores/roomStore'
import { useStreamStore } from '../stores/streamStore'
import { api } from '../services/api'
import { logger } from '../utils/logger'

// useStreamActions drives the broadcast lifecycle: start and stop the stream
// session for the current room.
export function useStreamActions() {
  const roomId = useRoomStore((s) => s.roomId)
  const participantId = useRoomStore((s) => s.participantId)
  const streamSessionId = useStreamStore((s) => s.streamSessionId)
  const setStreamState = useStreamStore((s) => s.setState)
  const setStreamStartInfo = useStreamStore((s) => s.setStreamStartInfo)
  const setStreamError = useStreamStore((s) => s.setError)
  const resetStream = useStreamStore((s) => s.reset)

  const handleStartStream = useCallback(async () => {
    if (!roomId || !participantId) return
    try {
      setStreamState('PROVISIONING')
      const result = await api.startStream(roomId, participantId)
      setStreamStartInfo(result.stream_session_id, { whip_url: result.whip_url, whip_bearer_token: result.whip_bearer_token })
      setStreamState('AWAITING_STREAM')
    } catch (err) {
      logger.error('Start stream failed:', err)
      setStreamError(String(err))
      setStreamState('FAILED')
    }
  }, [roomId, participantId, setStreamState, setStreamStartInfo, setStreamError])

  const handleStopStream = useCallback(async () => {
    if (!roomId || !participantId || !streamSessionId) return
    try {
      setStreamState('STOPPING')
      await api.stopStream(roomId, participantId, streamSessionId)
    } catch (err) {
      logger.error('Stop stream failed:', err)
    }
    resetStream()
  }, [roomId, participantId, streamSessionId, setStreamState, resetStream])

  return { startStream: handleStartStream, stopStream: handleStopStream }
}
