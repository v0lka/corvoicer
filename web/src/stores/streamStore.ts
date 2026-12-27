import { create } from 'zustand'
import { useListening } from './listening'
import type { JoinResult, StreamState, WhipInfo } from '../types'
import { useRoomStore, saveSessionToStorage, loadSessionFromStorage } from './roomStore'

const playbackDefaults = {
  sourceSince: null as number | null,
  waitingSince: null as number | null,
  preview: false,
  previewOff: false,
  audioBlocked: false,
  paused: false,
  hasFrame: false,
}
interface StreamStore extends Readonly<typeof playbackDefaults> {
  state: StreamState
  error: string | null
  whipInfo: WhipInfo | null
  streamSessionId: string | null
  setState: (state: StreamState) => void
  setError: (error: string | null) => void
  setWhipInfo: (info: WhipInfo | null) => void
  setStreamSessionId: (id: string | null) => void
  setStreamStartInfo: (streamSessionId: string, whipInfo: WhipInfo) => void
  reset: () => void
}

// Persist stream info to storage for reconnection
const persistStreamInfo = (whipInfo: WhipInfo | null, streamSessionId: string | null) => {
  const session = loadSessionFromStorage()
  const current = useRoomStore.getState()
  if (session && !session.leaving && session.participantId === current.participantId && session.roomId === current.roomId) {
    saveSessionToStorage({ ...session, whipInfo, streamSessionId })
  }
}

export const useStreamStore = create<StreamStore>((set) => ({
  ...playbackDefaults,
  state: 'IDLE',
  error: null,
  whipInfo: null,
  streamSessionId: null,
  // Keep failed stop attempts visible until the slot is confirmed free.
  setState: (state) =>
    set((s) => ({
      state,
      waitingSince: state === 'AWAITING_STREAM' ? (s.waitingSince ?? Date.now()) : s.waitingSince,
      error: state === 'IDLE' || state === 'PROVISIONING' ? null : s.error,
    })),
  setError: (error) => set({ error }),
  setWhipInfo: (whipInfo) => {
    const { streamSessionId } = useStreamStore.getState()
    persistStreamInfo(whipInfo, streamSessionId)
    set({ whipInfo })
  },
  setStreamSessionId: (streamSessionId) => {
    const { whipInfo } = useStreamStore.getState()
    persistStreamInfo(whipInfo, streamSessionId)
    set({ streamSessionId })
  },
  // Atomic setter that persists both whipInfo and streamSessionId together,
  // avoiding the race condition between sequential setWhipInfo + setStreamSessionId calls.
  setStreamStartInfo: (streamSessionId, whipInfo) => {
    persistStreamInfo(whipInfo, streamSessionId)
    set({ streamSessionId, whipInfo, waitingSince: Date.now() })
  },
  reset: () => {
    persistStreamInfo(null, null)
    set({ ...playbackDefaults, state: 'IDLE', error: null, whipInfo: null, streamSessionId: null })
  },
}))

export function sourceArrived(joined?: Date) {
  useStreamStore.setState((s) => ({
    error: s.error === 'occupied' || s.error === 'check' ? null : s.error,
    sourceSince: joined?.getTime() || s.sourceSince || Date.now(),
    state: s.state === 'STOPPING' || s.state === 'PROVISIONING' ? s.state : 'LIVE',
  }))
}

export function sourceLost() {
  useStreamStore.setState((s) => ({
    sourceSince: null,
    hasFrame: false,
    audioBlocked: false,
    state: s.state === 'LIVE' || s.state === 'AWAITING_STREAM' ? 'FAILED' : s.state,
  }))
}

export function receiving() {
  const { preview, previewOff } = useStreamStore.getState()
  return preview || (!useListening.getState().playing && !previewOff)
}

// A reservation from REST is never evidence of a LiveKit signal.
export function restoreSlot(slot: JoinResult['active_stream']) {
  const stream = useStreamStore.getState()
  if (!slot || !['active', 'starting'].includes(slot.state)) {
    stream.reset()
    return
  }
  if (stream.streamSessionId !== slot.stream_session_id) stream.reset()
  stream.setStreamSessionId(slot.stream_session_id)
  stream.setState('AWAITING_STREAM')
}
