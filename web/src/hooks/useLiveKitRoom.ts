import { useEffect, useRef, useState, useCallback } from 'react'
import {
  Room,
  RoomEvent,
  Track,
  RemoteTrack,
  RemoteTrackPublication,
  RemoteParticipant,
  Participant,
  LocalTrackPublication,
  DisconnectReason,
} from 'livekit-client'

import { followOutput } from '../services/output'
import { useListening, voiceGain, useProfile } from '../stores/listening'
import { useRoomStore } from '../stores/roomStore'
import { useStreamStore, sourceArrived, sourceLost, receiving } from '../stores/streamStore'
import { useParticipantStore, type Participant as StoredParticipant } from '../stores/participantStore'
import { logger } from '../utils/logger'
import { playJoinSound, playLeaveSound } from '../utils/sounds'
import { STREAM_IDENTITY_PREFIX } from '../types'

interface ParticipantMetadata {
  muted_by_owner?: boolean
}

export interface AudioProcessingOptions {
  noiseSuppression: boolean
  echoCancellation: boolean
}

// RoomRemovalReason is the subset of livekit-client DisconnectReason values
// that mean "the server removed this client from the room": the room was
// closed by the owner (PARTICIPANT_REMOVED from the close-room flow, or
// ROOM_CLOSED when the LiveKit room itself ends).
export type RoomRemovalReason = DisconnectReason.PARTICIPANT_REMOVED | DisconnectReason.ROOM_CLOSED

// UnrecoverableDisconnectReason is any Disconnected reason that neither the
// client requested (CLIENT_INITIATED), nor is a server-side removal
// (PARTICIPANT_REMOVED / ROOM_CLOSED), nor a duplicate-identity clash
// (DUPLICATE_IDENTITY). livekit-client emits Disconnected without a reason
// when its built-in reconnect policy is exhausted (observed in the short-TTL
// experiment: an outage of ~47 s ends with reason undefined), so undefined is
// part of this type and triggers the same recovery path.
export type UnrecoverableDisconnectReason = DisconnectReason | undefined

function subscribe(pub: RemoteTrackPublication, participant: RemoteParticipant) {
  const receive = participant.identity.startsWith(STREAM_IDENTITY_PREFIX)
    ? receiving() && (!useStreamStore.getState().preview || pub.kind === Track.Kind.Video)
    : pub.source === Track.Source.Microphone
  pub.setSubscribed(receive)
}

function syncSubscriptions(room: Room) {
  room.remoteParticipants.forEach((p) => p.trackPublications.forEach((pub) => subscribe(pub, p)))
}

export function useLiveKitRoom(
  params: { url: string; token: string; room_id: string } | null,
  audioProcessing: AudioProcessingOptions = { noiseSuppression: true, echoCancellation: true },
  onRemoved?: (reason: RoomRemovalReason) => void,
  onUnrecoverableDisconnect?: (reason: UnrecoverableDisconnectReason) => void
) {
  const roomState = useRoomStore((s) => s.state)
  const setReconnecting = useRoomStore((s) => s.setReconnecting)
  const setLiveConnected = useRoomStore((s) => s.setLiveConnected)
  const {
    setParticipants,
    addParticipant,
    removeParticipant,
    updateSpeaking,
    reset: resetParticipants,
  } = useParticipantStore.getState()
  const roomRef = useRef<Room | null>(null)
  const currentParams = useRef<typeof params>(null)
  const [streamTrack, setStreamTrack] = useState<RemoteTrack | null>(null)
  const [streamAudioTrack, setStreamAudioTrack] = useState<RemoteTrack | null>(null)
  // Latest stream tracks kept in refs so the LiveKit event handlers registered
  // once inside connect() can compare against them without stale closures.
  const streamTrackRef = useRef<RemoteTrack | null>(null)
  const streamAudioTrackRef = useRef<RemoteTrack | null>(null)
  const updateStreamTrack = useCallback((track: RemoteTrack | null) => {
    streamTrackRef.current = track
    setStreamTrack(track)
  }, [])
  const updateStreamAudioTrack = useCallback((track: RemoteTrack | null) => {
    streamAudioTrackRef.current = track
    setStreamAudioTrack(track)
  }, [])
  const [connected, setConnected] = useState(false)
  // Store remote participant voice audio elements
  const voiceAudioElementsRef = useRef<
    Map<string, { el: HTMLAudioElement; track: RemoteTrack; release: () => void }>
  >(new Map())
  const { playing, deaf, people } = useListening()
  const preview = useStreamStore((s) => s.preview)
  const previewOff = useStreamStore((s) => s.previewOff)
  const { voices } = useProfile()
  useEffect(() => {
    voiceAudioElementsRef.current.forEach(({ el }, id) => {
      el.volume = voiceGain(id)
    })
  }, [voices, deaf, people])
  useEffect(() => {
    if (connected && roomRef.current) syncSubscriptions(roomRef.current)
    if (!receiving()) updateStreamTrack(null)
    if (!receiving() || preview) updateStreamAudioTrack(null)
  }, [playing, preview, previewOff, connected, updateStreamTrack, updateStreamAudioTrack])
  const clearVoices = useCallback(() => {
    voiceAudioElementsRef.current.forEach(({ el, track, release }) => {
      release()
      track.detach(el)
      el.remove()
    })
    voiceAudioElementsRef.current.clear()
  }, [])
  // Latest onRemoved callback kept in a ref so the handlers registered once
  // inside connect() can call it without stale closures.
  const onRemovedRef = useRef(onRemoved)
  onRemovedRef.current = onRemoved
  // Same ref pattern for the auto-rejoin callback: connect() registers its
  // event handlers once, so it must always see the latest callback.
  const onUnrecoverableDisconnectRef = useRef(onUnrecoverableDisconnect)
  onUnrecoverableDisconnectRef.current = onUnrecoverableDisconnect

  const participantToStored = useCallback((p: Participant, isLocal: boolean): StoredParticipant => {
    // Parse metadata to get initial muted_by_owner state
    let isMutedByOwner = isLocal && useListening.getState().ownerMuted
    if (p.metadata) {
      try {
        const meta = JSON.parse(p.metadata) as ParticipantMetadata
        isMutedByOwner = meta.muted_by_owner ?? false
      } catch {
        // Invalid metadata, treat as not muted
      }
    }
    return {
      identity: p.identity,
      displayName: p.name || '—',
      isSpeaking: false,
      microphone: p.isMicrophoneEnabled,
      isLocal,
      isMutedByOwner,
    }
  }, [])

  const connect = useCallback(async () => {
    if (!params || roomRef.current) return

    const room = new Room({
      // Enable audio processing options
      audioCaptureDefaults: {
        noiseSuppression: audioProcessing.noiseSuppression,
        echoCancellation: audioProcessing.echoCancellation,
        autoGainControl: true,
      },
      // Optimize for voice chat
      adaptiveStream: true,
      dynacast: true,
    })
    roomRef.current = room
    currentParams.current = params

    const updateMic = (pub: { source: Track.Source }, person: Participant) => {
      if (pub.source === Track.Source.Microphone && roomRef.current === room)
        useParticipantStore.getState().setMicrophone(person.identity, person.isMicrophoneEnabled)
    }
    room.on(RoomEvent.TrackPublished, (pub, person) => {
      subscribe(pub, person)
      updateMic(pub, person)
    })
    room.on(RoomEvent.TrackUnpublished, updateMic)
    room.on(RoomEvent.LocalTrackPublished, updateMic)
    room.on(RoomEvent.LocalTrackUnpublished, updateMic)
    const updateMute = (pub: { source: Track.Source; track?: Track; isMuted: boolean }, person: Participant) => {
      if (roomRef.current !== room) return
      if (!person.identity.startsWith(STREAM_IDENTITY_PREFIX)) return updateMic(pub, person)
      const track = pub.track as RemoteTrack | undefined
      if (!track || !receiving()) return
      if (track.kind === Track.Kind.Video) updateStreamTrack(pub.isMuted ? null : track)
      if (track.kind === Track.Kind.Audio && !useStreamStore.getState().preview)
        updateStreamAudioTrack(pub.isMuted ? null : track)
    }
    room.on(RoomEvent.TrackMuted, updateMute)
    room.on(RoomEvent.TrackUnmuted, updateMute)
    room.on(
      RoomEvent.TrackSubscribed,
      (track: RemoteTrack, pub: RemoteTrackPublication, participant: RemoteParticipant) => {
        if (roomRef.current !== room) return
        if (participant.identity.startsWith(STREAM_IDENTITY_PREFIX)) {
          if (!receiving() || (useStreamStore.getState().preview && track.kind !== Track.Kind.Video)) {
            pub.setSubscribed(false)
            return
          }
          sourceArrived(participant.joinedAt)
          if (pub.isMuted) return
          if (track.kind === Track.Kind.Video) {
            logger.debug('[LiveKit] Setting stream video track')
            updateStreamTrack(track)
          } else if (track.kind === Track.Kind.Audio) {
            logger.debug('[LiveKit] Setting stream audio track')
            updateStreamAudioTrack(track)
          }
        } else if (track.kind === Track.Kind.Audio && pub.source === Track.Source.Microphone) {
          // Handle voice chat audio from other participants
          const previous = voiceAudioElementsRef.current.get(participant.identity)
          if (previous) {
            previous.release()
            previous.track.detach(previous.el)
            previous.el.remove()
          }
          const audioEl = track.attach() as HTMLAudioElement
          audioEl.volume = voiceGain(participant.identity)
          audioEl.autoplay = true
          voiceAudioElementsRef.current.set(participant.identity, {
            el: audioEl,
            track,
            release: followOutput(audioEl),
          })
        }
      }
    )

    room.on(
      RoomEvent.TrackUnsubscribed,
      (track: RemoteTrack, pub: RemoteTrackPublication, participant: RemoteParticipant) => {
        if (track === streamTrackRef.current) {
          updateStreamTrack(null)
        } else if (track === streamAudioTrackRef.current) {
          updateStreamAudioTrack(null)
        } else if (
          track.kind === Track.Kind.Audio &&
          pub.source === Track.Source.Microphone &&
          !participant.identity.startsWith(STREAM_IDENTITY_PREFIX)
        ) {
          // Clean up voice audio element
          const audioEl = voiceAudioElementsRef.current.get(participant.identity)
          if (audioEl?.track === track) {
            audioEl.release()
            track.detach(audioEl.el)
            voiceAudioElementsRef.current.delete(participant.identity)
          }
        }
      }
    )

    room.on(RoomEvent.SignalReconnecting, () => setReconnecting(true))
    room.on(RoomEvent.Reconnecting, () => {
      setReconnecting(true)
    })

    room.on(RoomEvent.Reconnected, () => {
      syncSubscriptions(room)
      const ingress = Array.from(room.remoteParticipants.values()).find((p) =>
        p.identity.startsWith(STREAM_IDENTITY_PREFIX)
      )
      if (ingress) sourceArrived(ingress.joinedAt)
      else if (useStreamStore.getState().sourceSince) {
        updateStreamTrack(null)
        updateStreamAudioTrack(null)
        sourceLost()
      }
      setReconnecting(false)
    })

    room.on(RoomEvent.Disconnected, (reason?: DisconnectReason) => {
      if (roomRef.current !== room) return
      setConnected(false)
      useStreamStore.setState({ sourceSince: null, hasFrame: false, audioBlocked: false })
      updateStreamTrack(null)
      updateStreamAudioTrack(null)
      setReconnecting(false)
      setLiveConnected(false)
      resetParticipants()
      clearVoices()
      roomRef.current = null
      // Routing of the disconnect reason:
      // - server-side removal (room closed by the owner, kick) resets the
      //   client to the landing screen;
      // - a client-initiated disconnect (explicit leave/close, unmount) and a
      //   duplicate-identity clash (another tab with the same session) must
      //   not trigger any recovery — auto-rejoining a duplicate identity would
      //   just kick the other client back and forth;
      // - everything else (including an absent reason, which livekit-client
      //   emits once its built-in reconnect policy is exhausted, or a rejected
      //   token) is unrecoverable for the SDK: the session layer restores the
      //   connection through /rooms/rejoin.
      if (reason === DisconnectReason.PARTICIPANT_REMOVED || reason === DisconnectReason.ROOM_CLOSED) {
        onRemovedRef.current?.(reason)
      } else if (
        !useListening.getState().attempt &&
        reason !== DisconnectReason.CLIENT_INITIATED &&
        reason !== DisconnectReason.DUPLICATE_IDENTITY
      ) {
        onUnrecoverableDisconnectRef.current?.(reason)
      }
    })

    const parseParticipantMetadata = (metadata: string | undefined): ParticipantMetadata => {
      if (!metadata) return {}
      try {
        return JSON.parse(metadata) as ParticipantMetadata
      } catch {
        return {}
      }
    }

    const handleParticipantMetadata = (participant: Participant) => {
      const meta = parseParticipantMetadata(participant.metadata)
      const local = participant === room.localParticipant
      const mutedByOwner = meta.muted_by_owner ?? (local && useListening.getState().ownerMuted)
      if (local) useListening.setState({ ownerMuted: mutedByOwner })
      useParticipantStore.getState().setMutedByOwner(participant.identity, mutedByOwner)
    }

    room.on(RoomEvent.ParticipantConnected, (participant: RemoteParticipant) => {
      const isStreamParticipant = participant.identity.startsWith(STREAM_IDENTITY_PREFIX)

      if (!isStreamParticipant) {
        addParticipant(participantToStored(participant, false))

        // Handle initial metadata for the joining participant
        handleParticipantMetadata(participant)

        // Play join sound for non-stream participants
        playJoinSound()
      }

      if (isStreamParticipant) sourceArrived(participant.joinedAt)
    })

    room.on(RoomEvent.ParticipantMetadataChanged, (_, participant) => {
      if (participant === room.localParticipant && !participant.metadata)
        useListening.setState({ ownerMuted: false })
      handleParticipantMetadata(participant)
    })

    room.on(RoomEvent.ParticipantDisconnected, (participant: RemoteParticipant) => {
      removeParticipant(participant.identity)

      // Detect ingress participant disconnecting — stream has failed
      if (participant.identity.startsWith(STREAM_IDENTITY_PREFIX)) {
        updateStreamTrack(null)
        updateStreamAudioTrack(null)
        sourceLost()
      }

      // Play leave sound for non-stream participants
      if (!participant.identity.startsWith(STREAM_IDENTITY_PREFIX)) {
        playLeaveSound()
      }
    })

    room.on(RoomEvent.ActiveSpeakersChanged, (speakers: Participant[]) => {
      updateSpeaking(speakers.map((s) => s.identity))
    })

    // Use Vite's WSS proxy when frontend is on HTTPS, otherwise use server-provided URL
    const getLiveKitUrl = (serverUrl: string): string => {
      if (window.location.protocol === 'https:') {
        return `wss://${window.location.host}/livekit`
      }
      return serverUrl
    }

    try {
      await room.connect(getLiveKitUrl(params.url), params.token, { autoSubscribe: false })
      if (roomRef.current !== room) return
      setConnected(true)
      setReconnecting(false)
      setLiveConnected(true)

      // Initialize participants list
      const initial: StoredParticipant[] = [
        participantToStored(room.localParticipant, true),
        ...Array.from(room.remoteParticipants.values())
          .filter((p) => !p.identity.startsWith(STREAM_IDENTITY_PREFIX))
          .map((p) => participantToStored(p, false)),
      ]
      setParticipants(initial)

      // Handle initial metadata for all participants
      handleParticipantMetadata(room.localParticipant)
      room.remoteParticipants.forEach((p) => handleParticipantMetadata(p))

      // Check if ingress participant is already in the room with tracks
      for (const p of room.remoteParticipants.values()) {
        if (p.identity.startsWith(STREAM_IDENTITY_PREFIX)) {
          sourceArrived(p.joinedAt)
          if (receiving()) {
            p.trackPublications.forEach(({ track, isMuted }) => {
              if (isMuted) return
              if (track?.kind === Track.Kind.Video) updateStreamTrack(track)
              if (track?.kind === Track.Kind.Audio && !useStreamStore.getState().preview)
                updateStreamAudioTrack(track)
            })
          }
          break
        }
      }
    } catch (err) {
      if (roomRef.current !== room) return
      logger.error('LiveKit connect failed:', err)
      room.removeAllListeners?.()
      roomRef.current = null
      // A failed connect never emits RoomEvent.Disconnected (the connection
      // was never established), so the auto-rejoin loop — which waits on the
      // liveConnected flag instead of assuming success — would hang without
      // this signal. Report the failure and let the loop retry.
      setLiveConnected(false)
      if (!useListening.getState().attempt) onUnrecoverableDisconnectRef.current?.(undefined)
    }
  }, [
    clearVoices,
    params,
    setReconnecting,
    setLiveConnected,
    participantToStored,
    setParticipants,
    addParticipant,
    removeParticipant,
    updateSpeaking,
    resetParticipants,
    audioProcessing.noiseSuppression,
    audioProcessing.echoCancellation,
    updateStreamTrack,
    updateStreamAudioTrack,
  ])

  const disconnect = useCallback(() => {
    if (roomRef.current) {
      roomRef.current.removeAllListeners?.()
      roomRef.current.disconnect()
      clearVoices()
      updateStreamAudioTrack(null)
      roomRef.current = null
      setConnected(false)
      useStreamStore.setState({ sourceSince: null, hasFrame: false, audioBlocked: false })
      updateStreamTrack(null)
      setReconnecting(false)
      setLiveConnected(false)
      resetParticipants()
    }
  }, [clearVoices, setReconnecting, setLiveConnected, resetParticipants, updateStreamTrack, updateStreamAudioTrack])

  useEffect(() => {
    // A timed-out connect may still be pending when the retry receives a fresh JWT.
    if (roomRef.current && currentParams.current !== params) disconnect()
    if (roomState === 'CONNECTED' && params && !roomRef.current) {
      connect()
    } else if (roomState !== 'CONNECTED' && roomRef.current) {
      disconnect()
    }
  }, [roomState, params, connect, disconnect])

  useEffect(() => {
    return () => {
      disconnect()
    }
  }, [disconnect])

  // Handle noise suppression mode changes when room is already connected
  useEffect(() => {
    const room = roomRef.current
    if (!room || !connected) return

    const handleAudioProcessingChange = async () => {
      // Update room's audioCaptureDefaults so that BOTH the next mic track creation
      // and the restart below use the correct browser constraints.
      const defaults = room.options.audioCaptureDefaults
      if (defaults) {
        defaults.noiseSuppression = audioProcessing.noiseSuppression
        defaults.echoCancellation = audioProcessing.echoCancellation
      }

      // Find the local microphone track
      const audioPub = Array.from(room.localParticipant.trackPublications.values()).find(
        (pub): pub is LocalTrackPublication =>
          pub.track?.kind === Track.Kind.Audio && pub.source === Track.Source.Microphone
      )
      const track = audioPub?.track

      // No active mic track yet — the updated defaults will apply on the next mic enable.
      if (!track) return

      // Browser-native constraints (noiseSuppression/echoCancellation) are only
      // honored at getUserMedia time, so restart the track to apply them on the
      // live mic. Skip if muted to avoid disturbing a disabled microphone.
      if (defaults && !track.isMuted) {
        try {
          await track.restartTrack({ ...defaults })
        } catch (err) {
          logger.warn('Failed to restart mic track to apply audio processing:', err)
        }
      }
    }

    handleAudioProcessingChange()
  }, [audioProcessing.noiseSuppression, audioProcessing.echoCancellation, connected])

  return { room: roomRef.current, streamTrack, streamAudioTrack, connected }
}
