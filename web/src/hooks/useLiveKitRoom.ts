import { useEffect, useRef, useState, useCallback } from 'react'
import { Room, RoomEvent, Track, RemoteTrack, RemoteTrackPublication, RemoteParticipant, Participant, LocalTrackPublication, DisconnectReason } from 'livekit-client'
import { useRoomStore } from '../stores/roomStore'
import { useStreamStore } from '../stores/streamStore'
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

export function useLiveKitRoom(
  params: { url: string; token: string; room_id: string } | null,
  audioProcessing: AudioProcessingOptions = { noiseSuppression: true, echoCancellation: true },
  onRemoved?: (reason: RoomRemovalReason) => void,
  onUnrecoverableDisconnect?: (reason: UnrecoverableDisconnectReason) => void,
) {
  const roomState = useRoomStore((s) => s.state)
  const setReconnecting = useRoomStore((s) => s.setReconnecting)
  const setLiveConnected = useRoomStore((s) => s.setLiveConnected)
  const { setParticipants, addParticipant, removeParticipant, updateSpeaking, reset: resetParticipants } = useParticipantStore()
  const roomRef = useRef<Room | null>(null)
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
  const voiceAudioElementsRef = useRef<Map<string, HTMLAudioElement>>(new Map())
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
    let isMutedByOwner = false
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
      displayName: p.name || p.identity.slice(0, 8),
      isSpeaking: false,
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

    room.on(RoomEvent.TrackSubscribed, (track: RemoteTrack, pub: RemoteTrackPublication, participant: RemoteParticipant) => {
      logger.debug('[LiveKit] TrackSubscribed:', {
        participantIdentity: participant.identity,
        trackKind: track.kind,
        trackSource: pub.source,
        isStream: participant.identity.startsWith(STREAM_IDENTITY_PREFIX)
      })
      if (participant.identity.startsWith(STREAM_IDENTITY_PREFIX)) {
        // Handle OBS stream tracks (ingress)
        if (track.kind === Track.Kind.Video) {
          logger.debug('[LiveKit] Setting stream video track')
          updateStreamTrack(track)
        } else if (track.kind === Track.Kind.Audio) {
          logger.debug('[LiveKit] Setting stream audio track')
          updateStreamAudioTrack(track)
        }
      } else if (track.kind === Track.Kind.Audio && pub.source === Track.Source.Microphone) {
        // Handle voice chat audio from other participants
        const audioEl = track.attach() as HTMLAudioElement
        audioEl.autoplay = true
        voiceAudioElementsRef.current.set(participant.identity, audioEl)
      }
    })

    room.on(RoomEvent.TrackUnsubscribed, (track: RemoteTrack, pub: RemoteTrackPublication, participant: RemoteParticipant) => {
      if (track === streamTrackRef.current) {
        updateStreamTrack(null)
      } else if (track === streamAudioTrackRef.current) {
        updateStreamAudioTrack(null)
      } else if (track.kind === Track.Kind.Audio && pub.source === Track.Source.Microphone && !participant.identity.startsWith(STREAM_IDENTITY_PREFIX)) {
        // Clean up voice audio element
        const audioEl = voiceAudioElementsRef.current.get(participant.identity)
        if (audioEl) {
          track.detach(audioEl)
          voiceAudioElementsRef.current.delete(participant.identity)
        }
      }
    })

    room.on(RoomEvent.Reconnecting, () => {
      setReconnecting(true)
    })

    room.on(RoomEvent.Reconnected, () => {
      setReconnecting(false)
    })

    room.on(RoomEvent.Disconnected, (reason?: DisconnectReason) => {
      setConnected(false)
      updateStreamTrack(null)
      updateStreamAudioTrack(null)
      setReconnecting(false)
      setLiveConnected(false)
      resetParticipants()
      // Clean up all voice audio elements
      voiceAudioElementsRef.current.forEach((audioEl) => {
        audioEl.remove()
      })
      voiceAudioElementsRef.current.clear()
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
      } else if (reason !== DisconnectReason.CLIENT_INITIATED && reason !== DisconnectReason.DUPLICATE_IDENTITY) {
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
      const mutedByOwner = meta.muted_by_owner ?? false
      useParticipantStore.getState().setMutedByOwner(participant.identity, mutedByOwner)
    }

    room.on(RoomEvent.ParticipantConnected, (participant: RemoteParticipant) => {
      logger.debug('[LiveKit] ParticipantConnected:', participant.identity)
      const isStreamParticipant = participant.identity.startsWith(STREAM_IDENTITY_PREFIX)

      if (!isStreamParticipant) {
        addParticipant(participantToStored(participant, false))

        // Handle initial metadata for the joining participant
        handleParticipantMetadata(participant)

        // Play join sound for non-stream participants
        playJoinSound()
      }

      // Detect ingress participant joining -> stream is LIVE
      if (participant.identity.startsWith(STREAM_IDENTITY_PREFIX)) {
        logger.debug('[LiveKit] Stream participant detected, checking tracks:',
          Array.from(participant.trackPublications.values()).map(pub => ({
            kind: pub.kind,
            source: pub.source,
            subscribed: pub.isSubscribed
          }))
        )
        const { state } = useStreamStore.getState()
        // Set state to LIVE if we're awaiting stream (broadcaster) or if we're a viewer (IDLE state)
        if (state === 'AWAITING_STREAM' || state === 'IDLE') {
          useStreamStore.getState().setState('LIVE')
        }
      }
    })

    room.on(RoomEvent.ParticipantMetadataChanged, (metadata: string | undefined, participant: Participant) => {
      logger.debug('[LiveKit] ParticipantMetadataChanged:', participant.identity, metadata)
      const meta = parseParticipantMetadata(metadata)
      const mutedByOwner = meta.muted_by_owner ?? false
      useParticipantStore.getState().setMutedByOwner(participant.identity, mutedByOwner)
    })

    room.on(RoomEvent.ParticipantDisconnected, (participant: RemoteParticipant) => {
      removeParticipant(participant.identity)

      // Detect ingress participant disconnecting — stream has failed
      if (participant.identity.startsWith(STREAM_IDENTITY_PREFIX)) {
        const { state } = useStreamStore.getState()
        if (state !== 'STOPPING' && (state === 'LIVE' || state === 'AWAITING_STREAM')) {
          useStreamStore.getState().setState('FAILED')
        }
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
      await room.connect(getLiveKitUrl(params.url), params.token)
      logger.debug('[LiveKit] Connected to room, remote participants:',
        Array.from(room.remoteParticipants.values()).map(p => p.identity)
      )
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
          logger.debug('[LiveKit] Found existing stream participant:', p.identity)
          logger.debug('[LiveKit] Track publications:',
            Array.from(p.trackPublications.values()).map(pub => ({
              trackSid: pub.trackSid,
              kind: pub.kind,
              source: pub.source,
              isSubscribed: pub.isSubscribed,
              hasTrack: !!pub.track
            }))
          )
          const { state } = useStreamStore.getState()
          // Set state to LIVE if we're awaiting stream (broadcaster) or if we're a viewer (IDLE state)
          if (state === 'AWAITING_STREAM' || state === 'IDLE') {
            useStreamStore.getState().setState('LIVE')
          }

          // Check for existing tracks that might have been missed during reconnection
          p.trackPublications.forEach((pub) => {
            if (pub.track) {
              const track = pub.track as RemoteTrack
              if (track.kind === Track.Kind.Video) {
                updateStreamTrack(track)
              } else if (track.kind === Track.Kind.Audio) {
                updateStreamAudioTrack(track)
              }
            }
          })

          // Also set up listener for tracks that might subscribe later
          p.on('trackSubscribed', (track: RemoteTrack) => {
            if (track.kind === Track.Kind.Video) {
              updateStreamTrack(track)
            } else if (track.kind === Track.Kind.Audio) {
              updateStreamAudioTrack(track)
            }
          })

          break
        }
      }
    } catch (err) {
      logger.error('LiveKit connect failed:', err)
      roomRef.current = null
      // A failed connect never emits RoomEvent.Disconnected (the connection
      // was never established), so the auto-rejoin loop — which waits on the
      // liveConnected flag instead of assuming success — would hang without
      // this signal. Report the failure and let the loop retry.
      setLiveConnected(false)
    }
  }, [params, setReconnecting, setLiveConnected, participantToStored, setParticipants, addParticipant, removeParticipant, updateSpeaking, resetParticipants, audioProcessing.noiseSuppression, audioProcessing.echoCancellation, updateStreamTrack, updateStreamAudioTrack])

  const disconnect = useCallback(() => {
    if (roomRef.current) {
      roomRef.current.disconnect()
      roomRef.current = null
      setConnected(false)
      updateStreamTrack(null)
      setReconnecting(false)
      setLiveConnected(false)
      resetParticipants()
    }
  }, [setReconnecting, setLiveConnected, resetParticipants, updateStreamTrack])

  useEffect(() => {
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
        (pub): pub is LocalTrackPublication => pub.track?.kind === Track.Kind.Audio && pub.source === Track.Source.Microphone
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
