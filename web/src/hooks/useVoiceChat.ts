import { useCallback, useState, useEffect, useRef } from 'react'
import { Room, Track, LocalTrackPublication } from 'livekit-client'

import { useListening } from '../stores/listening'
import { useParticipantStore } from '../stores/participantStore'
import { logger } from '../utils/logger'

export interface VoiceChatOptions {
  noiseSuppression: boolean
  echoCancellation: boolean
}

export function useVoiceChat(
  room: Room | null,
  options: VoiceChatOptions = { noiseSuppression: true, echoCancellation: true },
  deviceId?: string
) {
  const [micEnabled, setMicEnabled] = useState(false)
  const [audioOptions, setAudioOptions] = useState<VoiceChatOptions>(options)

  const generation = useRef(0)
  const [micError, setMicError] = useState(false)
  const deaf = useListening((s) => s.deaf)
  useEffect(() => {
    setMicEnabled(false)
    setMicError(false)
    generation.current++
  }, [room])

  // Sync audioOptions from prop changes (e.g. parent updates mode)
  const { noiseSuppression, echoCancellation } = options
  useEffect(() => {
    setAudioOptions((prev) => {
      if (prev.noiseSuppression === noiseSuppression && prev.echoCancellation === echoCancellation) {
        return prev // no change needed, avoid unnecessary re-render
      }
      return { noiseSuppression, echoCancellation }
    })
  }, [noiseSuppression, echoCancellation])
  const participantId = room?.localParticipant?.identity
  const isMutedByOwner = useParticipantStore(
    (s) => !!participantId && !!s.participants.get(participantId)?.isMutedByOwner
  )

  const setMic = useCallback(
    async (enabled: boolean) => {
      if (!room || (enabled && (useListening.getState().deaf || isMutedByOwner))) return
      const run = ++generation.current
      setMicError(false)
      try {
        await room.localParticipant.setMicrophoneEnabled(enabled)
        if (run !== generation.current || (enabled && useListening.getState().deaf)) {
          if (enabled) await room.localParticipant.setMicrophoneEnabled(false)
          return
        }
        setMicEnabled(enabled)
      } catch {
        setMicError(true)
        if (!enabled) {
          // Fail closed even if signalling the mute failed.
          room.localParticipant.getTrackPublication(Track.Source.Microphone)?.track?.stop()
          setMicEnabled(false)
        }
      }
    },
    [room, isMutedByOwner]
  )
  const toggleMic = useCallback(() => setMic(!micEnabled), [setMic, micEnabled])

  useEffect(() => {
    if (deaf || isMutedByOwner) {
      generation.current++
      if (micEnabled) void setMic(false)
    }
  }, [deaf, isMutedByOwner, micEnabled, setMic])

  // Switch microphone device when deviceId changes
  const switchMicrophoneDevice = useCallback(
    async (newDeviceId: string) => {
      if (!room) return

      try {
        await room.switchActiveDevice('audioinput', newDeviceId)
      } catch (err) {
        logger.error('Failed to switch microphone device:', err)
      }
    },
    [room]
  )

  // Handle device changes
  useEffect(() => {
    if (!room || !deviceId) return

    // Only switch if mic is currently enabled
    if (micEnabled) {
      switchMicrophoneDevice(deviceId)
    }
  }, [room, deviceId, micEnabled, switchMicrophoneDevice])

  const setNoiseSuppression = useCallback((enabled: boolean) => {
    setAudioOptions((prev) => ({ ...prev, noiseSuppression: enabled }))
  }, [])

  const setEchoCancellation = useCallback((enabled: boolean) => {
    setAudioOptions((prev) => ({ ...prev, echoCancellation: enabled }))
  }, [])

  const getMicPublication = (): LocalTrackPublication | undefined => {
    if (!room) return undefined
    return Array.from(room.localParticipant.trackPublications.values()).find(
      (pub) => pub.track?.kind === Track.Kind.Audio && pub.source === Track.Source.Microphone
    ) as LocalTrackPublication | undefined
  }

  return {
    micEnabled,
    micError,
    isMutedByOwner,
    toggleMic,
    setMic,
    getMicPublication,
    noiseSuppression: audioOptions.noiseSuppression,
    echoCancellation: audioOptions.echoCancellation,
    setNoiseSuppression,
    setEchoCancellation,
  }
}
