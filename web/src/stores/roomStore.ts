import { create } from 'zustand'

import type { RoomState, WhipInfo } from '../types'
import { useListening } from './listening'

// Only the leave intent persists. Attempt counters belong to this page.
export interface Recovery {
  roomId: string
  participantId: string
  leaving: boolean
  attempt: number
  step: 'sending' | 'start' | 'backoff' | 'manual'
  full?: boolean
  fromStorage?: boolean
}

interface RoomStore {
  recovery: Recovery | null
  state: RoomState
  roomId: string | null
  participantId: string | null
  inviteToken: string | null
  role: 'owner' | 'member' | null
  reconnecting: boolean
  // liveConnected mirrors the actual LiveKit transport state, as opposed to
  // state, which the session layer sets before room.connect resolves. The
  // auto-rejoin loop in useSessionActions waits for it to turn true before
  // treating a rejoin as restored, so a connect failure cannot dead-end the
  // UI in an optimistic "CONNECTED".
  liveConnected: boolean
  setState: (state: RoomState) => void
  setRoomInfo: (roomId: string, participantId: string, role: 'owner' | 'member', inviteToken?: string) => void
  setReconnecting: (status: boolean) => void
  setLiveConnected: (connected: boolean) => void
  setRole: (role: string) => void
  reset: (recovery?: Recovery) => void
}

const STORAGE_KEY = 'corvoicer_session'

interface StoredSession {
  leaving?: boolean
  playing?: boolean
  roomId: string
  participantId: string
  inviteToken: string | null
  role: 'owner' | 'member'
  whipInfo: WhipInfo | null
  streamSessionId: string | null
}

export const saveSessionToStorage = (session: StoredSession) => {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(session))
  } catch {
    // Ignore storage errors
  }
}

export const loadSessionFromStorage = (): StoredSession | null => {
  try {
    const stored = localStorage.getItem(STORAGE_KEY)
    if (stored) {
      return JSON.parse(stored) as StoredSession
    }
  } catch {
    // Ignore storage errors
  }
  return null
}

export function updateStoredSession(changes: { playing: boolean } | Pick<StoredSession, 'whipInfo' | 'streamSessionId'>) {
  const session = loadSessionFromStorage()
  const current = useRoomStore.getState()
  if (session && !session.leaving && session.participantId === current.participantId && session.roomId === current.roomId) {
    saveSessionToStorage({ ...session, ...changes })
  }
}

// Do not clear another tab's session after a delayed response.
export function sameSession(
  a: Pick<StoredSession, 'roomId' | 'participantId'>,
  b: Pick<StoredSession, 'roomId' | 'participantId'>
) {
  return a.roomId === b.roomId && a.participantId === b.participantId
}

export const clearSessionStorage = (expected?: string | null) => {
  if (expected && loadSessionFromStorage()?.participantId !== expected) return
  try {
    localStorage.removeItem(STORAGE_KEY)
  } catch {
    // Ignore storage errors
  }
}

export const useRoomStore = create<RoomStore>((set, get) => ({
  recovery: null,
  state: 'NOT_CONNECTED',
  roomId: null,
  participantId: null,
  inviteToken: null,
  role: null,
  reconnecting: false,
  liveConnected: false,
  setState: (state) => set({ state }),
  setRoomInfo: (roomId, participantId, role, inviteToken) => {
    const { mode, playing } = useListening.getState()
    saveSessionToStorage({
      roomId,
      participantId,
      role,
      playing: mode === 'stream' ? playing : undefined,
      inviteToken: inviteToken ?? null,
      whipInfo: null,
      streamSessionId: null,
    })
    set({ recovery: null, roomId, participantId, role, inviteToken: inviteToken ?? null })
  },
  setReconnecting: (status) => set({ reconnecting: status }),
  setLiveConnected: (connected) => set({ liveConnected: connected }),
  setRole: (role) => set({ role: role as 'owner' | 'member' | null }),
  reset: (recovery) => {
    if (!recovery) clearSessionStorage(get().participantId ?? get().recovery?.participantId)
    set({
      recovery: recovery ?? null,
      state: 'NOT_CONNECTED',
      roomId: null,
      participantId: null,
      inviteToken: null,
      role: null,
      reconnecting: false,
      liveConnected: false,
    })
  },
}))
