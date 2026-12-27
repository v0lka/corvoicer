import { createContext, useEffect, useRef, useState } from 'react'

import { api } from '../services/api'
import { useListening } from '../stores/listening'
import { pollDelay } from './polling'
import { useRoomStore } from '../stores/roomStore'
import { useStreamStore } from '../stores/streamStore'
import type { DelegationCommand, DelegationView } from '../types'

type Action = DelegationCommand['action']
interface Access {
  view?: DelegationView
  wasAssigned?: boolean
  busy: boolean
  failed: boolean
  change: (action: Action, target?: string) => void
}

export const DelegationContext = createContext<Access>({ busy: false, failed: false, change: () => {} })

// Keep playback and voice separate from the local OBS capability. A delayed
// snapshot must not overwrite the result of a concurrent start or stop.
function reconcile(view: DelegationView, before: ReturnType<typeof useStreamStore.getState>) {
  const stream = useStreamStore.getState()
  if (
    view.can_broadcast &&
    (before.streamSessionId !== stream.streamSessionId ||
      before.state !== stream.state ||
      stream.state === 'PROVISIONING' ||
      stream.state === 'STOPPING')
  )
    return
  const id = (view.can_broadcast && view.own_stream_id) || null
  if (stream.streamSessionId !== id || (!id && stream.whipInfo)) {
    stream.setWhipInfo(null)
    stream.setStreamSessionId(id)
    stream.setError(null)
    useStreamStore.setState({ preview: false, waitingSince: id ? Date.now() : null })
    if (!stream.sourceSince) stream.setState(view.occupied ? 'AWAITING_STREAM' : 'IDLE')
  }
  if (!stream.sourceSince) {
    if (view.occupied && stream.state === 'IDLE') stream.setState('AWAITING_STREAM')
    if (!view.occupied && stream.state === 'AWAITING_STREAM') stream.setState('IDLE')
  }
}

export function useDelegation(): Access {
  const { roomId, participantId, liveConnected, reconnecting, state } = useRoomStore()
  const [online, setOnline] = useState(() => navigator.onLine)
  useEffect(() => {
    const update = () => setOnline(navigator.onLine)
    window.addEventListener('offline', update)
    window.addEventListener('online', update)
    return () => {
      window.removeEventListener('offline', update)
      window.removeEventListener('online', update)
    }
  }, [])
  const connected = online && state === 'CONNECTED' && liveConnected && !reconnecting
  const [snapshot, setSnapshot] = useState<{ session: string; view: DelegationView }>()
  const [assignedSession, setAssignedSession] = useState<string>()
  const [failed, setFailed] = useState(false)
  const [busy, setBusy] = useState(false)
  const request = useRef<(action: Action, version?: number, target?: string) => void>()
  const mutedGrant = useRef<{ session: string; version: number }>()
  // A snapshot belongs to one room/participant session: drop it only when the
  // identity changes, never on a failed poll or a transient reconnect.
  useEffect(() => {
    setSnapshot(undefined)
  }, [roomId, participantId])
  useEffect(() => {
    setFailed(false)
    setBusy(false)
    if (!connected || !roomId || !participantId) return
    let active: AbortController | undefined
    let writing = false
    let failures = 0
    let timer: number
    const send = async (action: Action, version?: number, target?: string) => {
      const sync = action === 'sync'
      if (writing || (sync && active)) return
      clearTimeout(timer)
      active?.abort()
      const controller = new AbortController()
      active = controller
      writing = !sync
      if (!sync) setBusy(true)
      const before = useStreamStore.getState()
      const timeout = setTimeout(() => controller.abort(), 8000)
      try {
        const view = await api.delegation(
          roomId,
          { action, version, target_id: target, participant_session_id: participantId },
          controller.signal
        )
        if (controller !== active || useRoomStore.getState().participantId !== participantId) return
        if (
          view.selected &&
          view.can_broadcast &&
          (mutedGrant.current?.session !== participantId || mutedGrant.current.version !== view.version)
        ) {
          mutedGrant.current = { session: participantId, version: view.version }
          useListening.setState({ streamMuted: true })
        }
        setAssignedSession(
          view.selected || (useRoomStore.getState().role === 'owner' && view.target_id) ? participantId : undefined
        )
        reconcile(view, before)
        failures = 0
        setSnapshot({ session: participantId, view })
        setFailed(false)
      } catch {
        if (controller !== active) return
        failures++
        setFailed(true)
      } finally {
        clearTimeout(timeout)
        if (controller === active) {
          active = undefined
          timer = window.setTimeout(refresh, pollDelay('delegation', failures))
          writing = false
          setBusy(false)
        }
      }
    }
    request.current = send
    const refresh = () => void send('sync')
    refresh()
    window.addEventListener('focus', refresh)

    return () => {
      request.current = undefined
      active?.abort()
      active = undefined
      clearTimeout(timer)
      window.removeEventListener('focus', refresh)
    }
  }, [connected, roomId, participantId])
  const view = snapshot?.session === participantId ? snapshot.view : undefined
  return {
    view,
    wasAssigned: assignedSession === participantId,
    busy,
    failed,
    change: (action, target) => request.current?.(action, view?.version, target),
  }
}
