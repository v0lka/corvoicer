import { useEffect, useRef } from 'react'
import type { Dispatch, SetStateAction } from 'react'

import { api } from '../services/api'
import { initListening } from '../stores/listening'
import { loadSessionFromStorage, sameSession, useRoomStore } from '../stores/roomStore'
import { useStreamStore, restoreSlot } from '../stores/streamStore'
import type { LiveKitParams } from '../types'
import { confirmLeave, isTerminalRejoinError, recoveryAfterFailure, REJOIN_BACKOFF_MS } from './useSessionActions'

// A leave intent takes precedence over both rejoin and a new invitation.
// Only the session IDs are needed for retries. OBS data stays out of the
// runtime stream store until the server confirms the exact reservation.
export function useSessionRestore(
  setLkParams: Dispatch<SetStateAction<LiveKitParams | null>>,
  setDisplayName: (value: string) => void,
  skip = false,
  reportFailure?: (err: unknown) => void,
  clearError?: () => void
) {
  const task = useRoomStore((s) => s.recovery)
  const initialized = useRef(false)
  useEffect(() => {
    if (initialized.current) return
    initialized.current = true
    const saved = loadSessionFromStorage()
    if (!saved || (skip && !saved.leaving)) return
    const { roomId, participantId } = saved
    useRoomStore.setState({
      state: 'CONNECTING',
      recovery: { roomId, participantId, leaving: !!saved.leaving, fromStorage: true, attempt: 1, step: 'start' },
    })
  }, [skip])

  useEffect(() => {
    if (!task || task.step === 'manual' || task.step === 'sending') return
    let disposed = false
    const current = () => !disposed && useRoomStore.getState().recovery === task
    if (task.step === 'backoff') {
      const timer = setTimeout(
        () => {
          if (current()) useRoomStore.setState({ recovery: { ...task, attempt: task.attempt + 1, step: 'start' } })
        },
        REJOIN_BACKOFF_MS[task.attempt - 1]
      )
      return () => {
        disposed = true
        clearTimeout(timer)
      }
    }

    async function run() {
      if (!task || !current()) return
      const room = useRoomStore.getState()
      const saved = loadSessionFromStorage()
      const superseded = () => {
        const latest = loadSessionFromStorage()
        if (task.leaving) return false
        if (latest ? sameSession(latest, task) && !latest.leaving : !task.fromStorage) return false
        useRoomStore.setState({ state: 'NOT_CONNECTED', recovery: null })
        return true
      }
      try {
        if (task.leaving) {
          await confirmLeave(task)
          if (current()) {
            room.reset()
            clearError?.()
          }
          return
        }
        if (superseded()) return
        const result = await api.rejoinRoom(task.participantId)
        if (!current()) return
        if (superseded()) return
        if (
          result.room_id !== task.roomId ||
          result.participant_session_id !== task.participantId ||
          (result.role !== 'member' && result.role !== 'owner')
        ) {
          throw new Error('Session mismatch')
        }
        const broadcaster = result.role === 'owner' || !!result.active_stream
        const playing = typeof saved?.playing === 'boolean' ? saved.playing : !broadcaster
        initListening(result, broadcaster, playing)
        room.setRoomInfo(task.roomId, task.participantId, result.role, saved?.inviteToken || undefined)
        setDisplayName(result.display_name)
        restoreSlot(result.active_stream)
        const stream = useStreamStore.getState()
        if (saved?.whipInfo && saved.streamSessionId && saved.streamSessionId === stream.streamSessionId) {
          stream.setWhipInfo(saved.whipInfo)
        }
        setLkParams({ url: result.livekit_url, token: result.livekit_token, room_id: result.room_id })
        clearError?.()
        room.setState('CONNECTED')
      } catch (err) {
        if (!current() || superseded()) return
        if (isTerminalRejoinError(err)) {
          room.reset()
          reportFailure?.(err)
        } else {
          room.reset(recoveryAfterFailure(task, err))
        }
      }
    }
    void run()
    return () => {
      disposed = true
    }
  }, [task, reportFailure, clearError, setDisplayName, setLkParams])

  return {
    isRestoringSession: !!task,
    recovery: task && {
      leaving: task.leaving,
      full: task.full,
      attempt: task.attempt,
      step: task.step,
      retry: () => {
        if (task.step !== 'manual' || useRoomStore.getState().recovery !== task) return
        useRoomStore.setState({ recovery: { ...task, attempt: 1, step: 'start', full: false } })
      },
      forget: () => {
        if (useRoomStore.getState().recovery !== task) return
        useRoomStore.getState().reset()
        clearError?.()
      },
    },
  }
}
