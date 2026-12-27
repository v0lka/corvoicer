import { useCallback, useEffect, useRef } from 'react'
import { RoomEvent, type Room, type RemoteParticipant } from 'livekit-client'

import { api } from '../services/api'
import { cancelMessageSpeech } from '../services/speech'
import { useChatStore } from '../stores/chatStore'
import { hintFloor, pollDelay } from './polling'
import { useRoomStore } from '../stores/roomStore'
import { STREAM_IDENTITY_PREFIX, type ChatCommand, type ChatHistoryResponse } from '../types'

const topic = 'corvoicer.chat.signal.v1'
const stop = 0,
  typing = 1,
  refresh = 2
export type ChatAction = Omit<ChatCommand, 'participant_session_id'>
export type ChatControls = ReturnType<typeof useChatSync>

function apply(page: ChatHistoryResponse, source: 'sync' | 'command') {
  for (const row of page.messages) if (row.deleted || row.edited) cancelMessageSpeech(row)
  useChatStore.getState().apply(page, source)
}

export function useChatSync(room: Room | null) {
  const { roomId, participantId, liveConnected, reconnecting } = useRoomStore()
  const ready = useChatStore((s) => s.cursor !== null)
  const active = liveConnected && !reconnecting
  const last = useRef(0)
  const publish = useCallback(
    (signal: number) => {
      if (!room || !active) return
      void room.localParticipant.sendText(String(signal), { topic }).catch(() => {})
    },
    [active, room]
  )
  const changed = useCallback(() => publish(refresh), [publish])
  const input = useCallback(
    (started: boolean) => {
      if (started && Date.now() - last.current < 350) return
      last.current = started ? Date.now() : 0
      publish(started ? typing : stop)
    },
    [publish]
  )
  const command = useCallback(
    async (cmd: ChatAction) => {
      if (!roomId || !participantId || !active) throw new Error('offline')
      const result = await api.chat(roomId, { ...cmd, participant_session_id: participantId })
      if (useRoomStore.getState().participantId !== participantId) throw new Error('session changed')
      if (cmd.action !== 'search' && cmd.action !== 'context') {
        apply(result, 'command')
        changed()
      }
      return result
    },
    [active, roomId, participantId, changed]
  )

  useEffect(() => {
    if (!room || !active || !roomId || !participantId) return
    const timers = new Map<string, number>()
    const forget = ({ identity }: Pick<RemoteParticipant, 'identity'>) => {
      window.clearTimeout(timers.get(identity))
      timers.delete(identity)
      useChatStore.setState((s) => ({ typing: s.typing.filter((id) => id !== identity) }))
    }
    let disposed = false,
      busy = false
    let next: number
    let failures = 0
    let earliest = 0
    let due = Infinity
    // The packet is a hint, never a state change. Coalesce bursts, periodically
    // reconcile missed hints and fetch subsequent pages without skipping a row.
    const sync = async () => {
      const after = useChatStore.getState().cursor
      if (after === null || busy || disposed) return
      busy = true
      clearTimeout(next)
      next = 0
      due = Infinity
      try {
        const result = await api.chat(roomId, { action: 'sync', participant_session_id: participantId, after })
        if (disposed || useRoomStore.getState().participantId !== participantId) return
        apply(result, 'sync')
        failures = 0
        if (result.more) due = 0
      } catch {
        failures++
      } finally {
        busy = false
        if (!disposed) {
          const delay = pollDelay('chat', failures)
          earliest = Date.now() + (failures ? delay : hintFloor())
          const hinted = due !== Infinity
          due = Infinity
          schedule(!hinted)
        }
      }
    }
    // A hint can bring the next poll forward, never add a second loop.
    function schedule(periodic = false) {
      if (disposed) return
      const delay = periodic ? pollDelay('chat', failures) : 180 + Math.random() * 350
      const target = Math.max(Date.now() + delay, earliest)
      if (target >= due) return
      due = target
      if (busy) return
      clearTimeout(next)
      next = window.setTimeout(() => void sync(), target - Date.now())
    }
    // DataReceived may omit the participant before the roster catches up.
    // Text streams preserve the SDK sender identity even in that window.
    room.registerTextStreamHandler(topic, async (reader, p) => {
      if (
        !p.identity ||
        p.identity === room.localParticipant.identity ||
        p.identity.startsWith(STREAM_IDENTITY_PREFIX)
      )
        return
      let code = ''
      try {
        for await (const part of reader) {
          code += part
          if (code.length > 1) return
        }
      } catch {
        return
      }
      if (disposed) return
      if (code === String(refresh)) {
        schedule()
        return
      }
      if (code === String(stop)) {
        forget(p)
        return
      }
      if (code !== String(typing) || (!timers.has(p.identity) && timers.size >= 64)) return
      window.clearTimeout(timers.get(p.identity))
      timers.set(
        p.identity,
        window.setTimeout(() => forget(p), 4000)
      )
      useChatStore.setState((s) => (s.typing.includes(p.identity) ? s : { typing: [...s.typing, p.identity] }))
    })
    room.on(RoomEvent.ParticipantDisconnected, forget)
    if (ready) void sync()
    return () => {
      disposed = true
      clearTimeout(next)
      timers.forEach((id) => window.clearTimeout(id))
      room.unregisterTextStreamHandler(topic)
      room.off(RoomEvent.ParticipantDisconnected, forget)
      useChatStore.setState({ typing: [] })
    }
  }, [room, active, roomId, participantId, ready])
  return { command, input, changed }
}
