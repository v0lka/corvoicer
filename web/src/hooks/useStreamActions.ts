import { useCallback, useEffect, useLayoutEffect, useRef } from 'react'

import { useRoomStore } from '../stores/roomStore'
import { useStreamStore } from '../stores/streamStore'
import { api } from '../services/api'

export function useStreamActions(version: number | null) {
  const roomId = useRoomStore((s) => s.roomId)
  const participantId = useRoomStore((s) => s.participantId)
  const allowed = version !== null
  const grant = useRef(version)
  const generation = useRef(0)
  useLayoutEffect(() => {
    grant.current = version
    generation.current++
    return () => {
      grant.current = null
    }
  }, [version])
  useEffect(() => {
    const stream = useStreamStore.getState()
    if (!allowed && (stream.state === 'PROVISIONING' || stream.state === 'STOPPING'))
      stream.setState(stream.sourceSince ? 'LIVE' : stream.streamSessionId ? 'AWAITING_STREAM' : 'IDLE')
  }, [allowed])
  const state = useStreamStore((s) => s.state)
  const current = useCallback(
    () => useRoomStore.getState().participantId === participantId && useRoomStore.getState().roomId === roomId,
    [participantId, roomId]
  )

  const startStream = useCallback(async () => {
    const stream = useStreamStore.getState()
    if (
      !roomId ||
      !participantId ||
      !current() ||
      version === null ||
      grant.current !== version ||
      stream.streamSessionId ||
      !['IDLE', 'FAILED'].includes(stream.state)
    )
      return
    const started = generation.current
    stream.setState('PROVISIONING')
    try {
      const result = await api.startStream(roomId, participantId, version)
      if (!current() || started !== generation.current || grant.current !== version) return
      stream.setStreamStartInfo(result.stream_session_id, {
        whip_url: result.whip_url,
        whip_bearer_token: result.whip_bearer_token,
      })
      stream.setState(useStreamStore.getState().sourceSince ? 'LIVE' : 'AWAITING_STREAM')
    } catch {
      if (current() && started === generation.current && grant.current === version) {
        stream.setError('start')
        stream.setState('FAILED')
      }
    }
  }, [roomId, participantId, current, version])

  const stopStream = useCallback(async () => {
    const stream = useStreamStore.getState()
    const id = stream.streamSessionId
    if (
      !roomId ||
      !participantId ||
      !current() ||
      version === null ||
      grant.current !== version ||
      !id ||
      stream.state === 'STOPPING'
    )
      return
    stream.setState('STOPPING')
    try {
      const result = await api.stopStream(roomId, participantId, id)
      if (!result.stopped) throw new Error('Unconfirmed')
      if (current() && id === useStreamStore.getState().streamSessionId) stream.reset()
    } catch {
      if (!current() || id !== useStreamStore.getState().streamSessionId) return
      const source = useStreamStore.getState().sourceSince
      stream.setState(source ? 'LIVE' : stream.sourceSince ? 'FAILED' : stream.state)
      stream.setError('stop')
    }
  }, [roomId, participantId, current, version])

  const checkStream = useCallback(async () => {
    const snapshot = useStreamStore.getState()
    if (!roomId || !current() || snapshot.state === 'STOPPING' || snapshot.state === 'PROVISIONING') return
    const valid = () => {
      const now = useStreamStore.getState()
      return (
        current() &&
        snapshot.streamSessionId === now.streamSessionId &&
        snapshot.state === now.state &&
        snapshot.sourceSince === now.sourceSince
      )
    }
    try {
      const occupied = await api.streamSlot(roomId)
      if (!valid()) return
      if (!occupied) {
        snapshot.reset()
        return
      }
      if (allowed) snapshot.setError('occupied')
    } catch {
      if (valid() && allowed) snapshot.setError('check')
    }
  }, [roomId, current, allowed])

  // The ingress-ended webhook may free a slot after the source disappeared.
  useEffect(() => {
    // A legacy join reservation needs a fallback until the first delegation
    // snapshot takes over. A waiting viewer thereafter has no private ID.
    if (!allowed && state === 'AWAITING_STREAM' && useStreamStore.getState().streamSessionId) {
      const interval = setInterval(() => {
        if (useStreamStore.getState().streamSessionId) void checkStream()
      }, 15000)
      return () => clearInterval(interval)
    }
    if (state !== 'FAILED' || useStreamStore.getState().error) return
    const timer = setTimeout(() => void checkStream(), 3000)
    return () => clearTimeout(timer)
  }, [state, checkStream, allowed])
  return { startStream, stopStream, checkStream }
}
