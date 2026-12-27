import { useCallback, useEffect, useRef, useState } from 'react'

import { api, ApiError } from '../services/api'
import { pollDelay } from './polling'
import { useRoomStore } from '../stores/roomStore'
import type { CinemaCommand, CinemaView } from '../types'

export type Change = Omit<CinemaCommand, 'participant_session_id' | 'version'>
export interface Snapshot {
  view: CinemaView
  received: number
}

export function remaining({ view, received }: Snapshot, now: number) {
  if (!view.deadline) return 0
  return Math.max(0, Math.ceil((Date.parse(view.deadline) - Date.parse(view.server_time) - (now - received)) / 1000))
}

export function isNewer(old: CinemaView | undefined, next: CinemaView) {
  return (
    !old ||
    next.version > old.version ||
    (next.version === old.version && Date.parse(next.server_time) > Date.parse(old.server_time))
  )
}

export function canRepeat(change: Change, previous: CinemaView, next: CinemaView) {
  if (previous.context_version !== next.context_version || next.version <= previous.version) return false
  if (change.action === 'vote') return !!next.poll && !next.poll.totals && previous.poll?.choice === next.poll.choice
  if (!['status', 'request', 'withdraw', 'issue'].includes(change.action)) return false
  const a = previous.people.find((p) => p.self)
  const b = next.people.find((p) => p.self)
  return !!a && !!b && a.status === b.status && a.issue === b.issue && a.request === b.request
}

// Keep the countdown on a local clock even as polling intervals grow.
// Nothing from a previous connection may replace a fresh snapshot.
export function useCinema() {
  const { roomId, participantId, liveConnected, reconnecting } = useRoomStore()
  const connected = liveConnected && !reconnecting
  const [snapshot, setSnapshot] = useState<Snapshot>()
  const [error, setError] = useState('')
  const [offline, setOffline] = useState(true)
  const [busy, setBusy] = useState(false)
  const connection = useRef<AbortController | null>(null)
  const pending = useRef(false)
  const accept = useCallback((view: CinemaView) => {
    const received = performance.now()
    setSnapshot((old) => (isNewer(old?.view, view) ? { view, received } : old))
    setOffline(false)
  }, [])
  const sync = useCallback(async () => {
    const signal = connection.current?.signal
    if (!signal || !roomId || !participantId) return
    try {
      const view = await api.cinema(roomId, { action: 'sync', participant_session_id: participantId }, signal)
      if (!signal.aborted) {
        accept(view)
        return view
      }
    } catch {
      if (!signal.aborted) setOffline(true)
    }
  }, [accept, roomId, participantId])
  useEffect(() => {
    setOffline(true)
    setBusy(false)
    pending.current = false
    if (!connected) return
    const controller = new AbortController()
    connection.current = controller
    let timer: number
    let failures = 0
    async function poll() {
      if (!pending.current) failures = (await sync()) ? 0 : failures + 1
      if (!controller.signal.aborted) timer = window.setTimeout(poll, pollDelay('cinema', failures))
    }
    void poll()
    function focus() {
      if (!document.hidden) void sync()
    }
    document.addEventListener('visibilitychange', focus)
    return () => {
      controller.abort()
      connection.current = null
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', focus)
    }
  }, [connected, sync])

  const send = async (change: Change) => {
    const signal = connection.current?.signal
    if (!signal || pending.current || !snapshot || !roomId || !participantId) return false
    pending.current = true
    setBusy(true)
    setError('')
    try {
      const submit = (version: number) =>
        api.cinema(roomId, { ...change, participant_session_id: participantId, version }, signal)
      const view = await submit(snapshot.view.version).catch(async (e: unknown) => {
        if (signal.aborted || !(e instanceof ApiError) || e.code !== 'CINEMA_VERSION') throw e
        const current = await sync()
        if (!current || signal.aborted || !canRepeat(change, snapshot.view, current)) throw e
        return submit(current.version)
      })
      if (signal.aborted) return false
      accept(view)
      return true
    } catch (e) {
      if (!signal.aborted) {
        setError(e instanceof ApiError && e.code ? e.code : 'failed')
        await sync()
      }
      return false
    } finally {
      if (!signal.aborted) {
        pending.current = false
        setBusy(false)
      }
    }
  }
  const [now, setNow] = useState(() => performance.now())
  useEffect(() => {
    if (!connected || !snapshot?.view.deadline) return
    const tick = () => setNow(performance.now())
    tick()
    const timer = setInterval(tick, 200)
    const end = Date.parse(snapshot.view.deadline) - Date.parse(snapshot.view.server_time)
    const check = setTimeout(() => void sync(), Math.max(0, end + 50 - (performance.now() - snapshot.received)) + Math.random() * 450)
    return () => {
      clearInterval(timer)
      clearTimeout(check)
    }
  }, [connected, snapshot, sync])
  return {
    view: snapshot?.view,
    seconds: snapshot ? remaining(snapshot, Math.max(now, snapshot.received)) : 0,
    send,
    disabled: busy || offline || !connected,
    offline,
    error,
    clear: () => setError(''),
    sync,
  }
}
