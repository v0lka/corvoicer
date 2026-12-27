import { act, renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as livekit from 'livekit-client'

import { initListening, useListening, setPerson } from '../../stores/listening'
import { useParticipantStore } from '../../stores/participantStore'
import { useRoomStore } from '../../stores/roomStore'
import { useStreamStore } from '../../stores/streamStore'
import { STREAM_IDENTITY_PREFIX } from '../../types'
import { useLiveKitRoom } from '../useLiveKitRoom'

// The room-event handlers are the only place where the stream state machine
// leaves AWAITING_STREAM/IDLE for LIVE and enters FAILED, so livekit-client is
// replaced by an event-emitting fake Room to drive those transitions directly.
vi.mock('livekit-client', () => {
  type Handler = (...args: unknown[]) => void

  class FakeRoom {
    static instances: FakeRoom[] = []
    static seedRemoteParticipants: unknown[] = []

    handlers = new Map<string, Set<Handler>>()
    connected = false
    localParticipant = {
      identity: 'local-participant',
      name: 'Local User',
      metadata: undefined as string | undefined,
      trackPublications: new Map<string, unknown>(),
    }
    remoteParticipants = new Map<string, unknown>()
    options = {
      audioCaptureDefaults: { noiseSuppression: true, echoCancellation: true },
    }

    constructor() {
      FakeRoom.instances.push(this)
      for (const participant of FakeRoom.seedRemoteParticipants) {
        const identity = (participant as { identity: string }).identity
        this.remoteParticipants.set(identity, participant)
      }
    }

    on(event: string, handler: Handler) {
      const handlers = this.handlers.get(event) ?? new Set<Handler>()
      handlers.add(handler)
      this.handlers.set(event, handlers)
      return this
    }

    off(event: string, handler: Handler) {
      this.handlers.get(event)?.delete(handler)
      return this
    }

    emit(event: string, ...args: unknown[]) {
      for (const handler of this.handlers.get(event) ?? []) {
        handler(...args)
      }
    }

    async connect() {
      this.connected = true
    }

    disconnect() {
      this.connected = false
    }
  }

  return {
    Room: FakeRoom,
    RoomEvent: {
      TrackPublished: 'trackPublished',
      TrackMuted: 'trackMuted',
      TrackUnmuted: 'trackUnmuted',
      TrackSubscribed: 'trackSubscribed',
      TrackUnsubscribed: 'trackUnsubscribed',
      Reconnecting: 'reconnecting',
      Reconnected: 'reconnected',
      Disconnected: 'disconnected',
      ParticipantConnected: 'participantConnected',
      ParticipantMetadataChanged: 'participantMetadataChanged',
      ParticipantDisconnected: 'participantDisconnected',
      ActiveSpeakersChanged: 'activeSpeakersChanged',
      ChatMessage: 'chatMessage',
    },
    Track: {
      Kind: { Video: 'video', Audio: 'audio' },
      Source: { Microphone: 'microphone', Camera: 'camera', ScreenShare: 'screen_share' },
    },
    DisconnectReason: {
      UNKNOWN_REASON: 0,
      CLIENT_INITIATED: 1,
      DUPLICATE_IDENTITY: 2,
      SERVER_SHUTDOWN: 3,
      PARTICIPANT_REMOVED: 4,
      ROOM_DELETED: 5,
      STATE_MISMATCH: 6,
      JOIN_FAILURE: 7,
      MIGRATION: 8,
      SIGNAL_CLOSE: 9,
      ROOM_CLOSED: 10,
      USER_UNAVAILABLE: 11,
      USER_REJECTED: 12,
      SIP_TRUNK_FAILURE: 13,
    },
    roomInstances: FakeRoom.instances,
    seedRemoteParticipants: FakeRoom.seedRemoteParticipants,
  }
})

vi.mock('../../utils/sounds', () => ({
  playJoinSound: vi.fn(),
  playLeaveSound: vi.fn(),
}))

interface FakeRoomHandle {
  emit: (event: string, ...args: unknown[]) => void
  remoteParticipants: Map<string, unknown>
  connected: boolean
}

type EventHandler = (...args: unknown[]) => void

interface FakeParticipantLike {
  identity: string
  name: string
  metadata?: string
  trackPublications: Map<string, FakePublication>
  handlers: Map<string, Set<EventHandler>>
  on: (event: string, handler: EventHandler) => void
  emit: (event: string, ...args: unknown[]) => void
}

interface FakePublication {
  setSubscribed?: (enabled: boolean) => void
  track?: { kind: string }
  kind?: string
  source?: string
  isSubscribed?: boolean
  trackSid?: string
}

const livekitMock = livekit as unknown as {
  roomInstances: FakeRoomHandle[]
  seedRemoteParticipants: FakeParticipantLike[]
  DisconnectReason: {
    UNKNOWN_REASON: number
    CLIENT_INITIATED: number
    DUPLICATE_IDENTITY: number
    SERVER_SHUTDOWN: number
    PARTICIPANT_REMOVED: number
    ROOM_DELETED: number
    JOIN_FAILURE: number
    ROOM_CLOSED: number
    USER_REJECTED: number
    CONNECTION_TIMEOUT: number
    MEDIA_FAILURE: number
  }
}

const lkParams = { url: 'ws://livekit.test', token: 'lk-token', room_id: 'room-1' }

const makeParticipant = (
  identity: string,
  name: string,
  publications: FakePublication[] = [],
): FakeParticipantLike => {
  const handlers = new Map<string, Set<EventHandler>>()
  const trackPublications = new Map<string, FakePublication>()
  publications.forEach((pub, i) => {
    trackPublications.set(`pub-${i}`, pub)
  })
  return {
    identity,
    name,
    metadata: undefined,
    trackPublications,
    handlers,
    on: (event, handler) => {
      const set = handlers.get(event) ?? new Set<EventHandler>()
      set.add(handler)
      handlers.set(event, set)
    },
    emit: (event, ...args) => {
      for (const handler of handlers.get(event) ?? []) {
        handler(...args)
      }
    },
  }
}

const makeTrack = (kind: 'video' | 'audio') => ({
  kind,
  attach: vi.fn(() => ({ autoplay: false, remove: vi.fn() })),
  detach: vi.fn(),
})

const makePublication = (source: string) => ({ source })

const streamParticipant = () => makeParticipant(`${STREAM_IDENTITY_PREFIX}room-1`, 'OBS Ingress')
const voiceParticipant = () => makeParticipant('participant-2', 'Bob')

const mountConnected = async () => {
  useRoomStore.setState({ state: 'CONNECTED' })
  const view = renderHook(() => useLiveKitRoom(lkParams))
  await act(async () => {
    await Promise.resolve()
  })
  const room = livekitMock.roomInstances[0]
  expect(room).toBeDefined()
  return { ...view, room }
}

beforeEach(() => {
  initListening()
  localStorage.clear()
  livekitMock.roomInstances.length = 0
  livekitMock.seedRemoteParticipants.length = 0
  useRoomStore.setState({
    state: 'NOT_CONNECTED',
    roomId: null,
    participantId: null,
    inviteToken: null,
    role: null,
    reconnecting: false,
    liveConnected: false,
  })
  useStreamStore.setState({
    state: 'IDLE',
    error: null,
    whipInfo: null,
    streamSessionId: null,
  })
  useParticipantStore.getState().reset()
})

describe('useLiveKitRoom stream state transitions', () => {
  it('moves AWAITING_STREAM -> LIVE when the stream participant connects', async () => {
    const { room } = await mountConnected()

    act(() => {
      useStreamStore.setState({ state: 'AWAITING_STREAM' })
      room.emit('participantConnected', streamParticipant())
    })

    expect(useStreamStore.getState().state).toBe('LIVE')
  })

  it('moves a viewer from IDLE -> LIVE when the stream participant connects', async () => {
    const { room } = await mountConnected()

    act(() => {
      useStreamStore.setState({ state: 'IDLE' })
      room.emit('participantConnected', streamParticipant())
    })

    expect(useStreamStore.getState().state).toBe('LIVE')
  })

  it('does not move PROVISIONING to LIVE when the stream participant connects', async () => {
    const { room } = await mountConnected()

    act(() => {
      useStreamStore.setState({ state: 'PROVISIONING' })
      room.emit('participantConnected', streamParticipant())
    })

    expect(useStreamStore.getState().state).toBe('PROVISIONING')
  })

  it('moves AWAITING_STREAM -> LIVE when the stream participant is already in the room on connect', async () => {
    livekitMock.seedRemoteParticipants.push(streamParticipant())
    useStreamStore.setState({ state: 'AWAITING_STREAM' })

    await mountConnected()

    expect(useStreamStore.getState().state).toBe('LIVE')
  })

  it('moves LIVE -> FAILED when the stream participant disconnects', async () => {
    const { room } = await mountConnected()
    useStreamStore.setState({ state: 'LIVE' })

    act(() => {
      room.emit('participantDisconnected', streamParticipant())
    })

    expect(useStreamStore.getState().state).toBe('FAILED')
  })

  it('moves AWAITING_STREAM -> FAILED when the stream participant disconnects before going live', async () => {
    const { room } = await mountConnected()
    useStreamStore.setState({ state: 'AWAITING_STREAM' })

    act(() => {
      room.emit('participantDisconnected', streamParticipant())
    })

    expect(useStreamStore.getState().state).toBe('FAILED')
  })

  it('keeps STOPPING when the stream participant disconnects during a stop', async () => {
    const { room } = await mountConnected()
    useStreamStore.setState({ state: 'STOPPING' })

    act(() => {
      room.emit('participantDisconnected', streamParticipant())
    })

    expect(useStreamStore.getState().state).toBe('STOPPING')
  })

  it('leaves the stream state untouched for non-stream participants', async () => {
    const { room } = await mountConnected()
    useStreamStore.setState({ state: 'PROVISIONING' })

    act(() => {
      room.emit('participantConnected', voiceParticipant())
      room.emit('participantDisconnected', voiceParticipant())
    })

    expect(useStreamStore.getState().state).toBe('PROVISIONING')
  })
})

describe('useLiveKitRoom stream track refs', () => {
  it('sets the stream video track on TrackSubscribed and clears it on TrackUnsubscribed', async () => {
    const { room, result } = await mountConnected()
    const track = makeTrack('video')
    const participant = streamParticipant()

    act(() => {
      room.emit('trackSubscribed', track, makePublication('camera'), participant)
    })
    expect(result.current.streamTrack).toBe(track)
    expect(result.current.streamAudioTrack).toBeNull()

    act(() => {
      room.emit('trackUnsubscribed', track, makePublication('camera'), participant)
    })
    expect(result.current.streamTrack).toBeNull()
  })

  it('sets and clears the stream audio track without touching the video track', async () => {
    const { room, result } = await mountConnected()
    const video = makeTrack('video')
    const audio = makeTrack('audio')
    const participant = streamParticipant()

    act(() => {
      room.emit('trackSubscribed', video, makePublication('camera'), participant)
      room.emit('trackSubscribed', audio, makePublication('microphone'), participant)
    })
    expect(result.current.streamTrack).toBe(video)
    expect(result.current.streamAudioTrack).toBe(audio)

    act(() => {
      room.emit('trackUnsubscribed', audio, makePublication('microphone'), participant)
    })
    expect(result.current.streamAudioTrack).toBeNull()
    expect(result.current.streamTrack).toBe(video)
  })

  it('compares against the latest track after resubscribe (the handlers are registered once)', async () => {
    const { room, result } = await mountConnected()
    const first = makeTrack('video')
    const second = makeTrack('video')
    const participant = streamParticipant()

    act(() => {
      room.emit('trackSubscribed', first, makePublication('camera'), participant)
    })
    act(() => {
      room.emit('trackUnsubscribed', first, makePublication('camera'), participant)
    })
    expect(result.current.streamTrack).toBeNull()

    act(() => {
      room.emit('trackSubscribed', second, makePublication('camera'), participant)
    })
    expect(result.current.streamTrack).toBe(second)

    // A late unsubscribe for the old track must not clear the new one.
    act(() => {
      room.emit('trackUnsubscribed', first, makePublication('camera'), participant)
    })
    expect(result.current.streamTrack).toBe(second)
  })

  it('unsubscribing a voice microphone track detaches its audio element without clearing stream tracks', async () => {
    const { room, result } = await mountConnected()
    const streamVideo = makeTrack('video')
    const voiceTrack = makeTrack('audio')
    const voice = voiceParticipant()

    act(() => {
      room.emit('trackSubscribed', streamVideo, makePublication('camera'), streamParticipant())
      room.emit('trackSubscribed', voiceTrack, makePublication('microphone'), voice)
    })
    expect(result.current.streamTrack).toBe(streamVideo)
    expect(voiceTrack.attach).toHaveBeenCalledTimes(1)

    act(() => {
      room.emit('trackUnsubscribed', voiceTrack, makePublication('microphone'), voice)
    })
    expect(result.current.streamTrack).toBe(streamVideo)
    expect(voiceTrack.detach).toHaveBeenCalledTimes(1)
  })

  it('picks up tracks already published by a stream participant present on connect', async () => {
    const existingVideo = makeTrack('video')
    const existingParticipant = makeParticipant(`${STREAM_IDENTITY_PREFIX}room-1`, 'OBS Ingress', [
      { track: existingVideo, setSubscribed: vi.fn() },
    ])
    livekitMock.seedRemoteParticipants.push(existingParticipant)
    useStreamStore.setState({ state: 'IDLE' })

    const { result } = await mountConnected()

    expect(useStreamStore.getState().state).toBe('LIVE')
    expect(result.current.streamTrack).toBe(existingVideo)

    // Tracks subscribed after connect on the existing participant are picked up too.
    const lateAudio = makeTrack('audio')
    act(() => {
      livekitMock.roomInstances.at(-1)!.emit('trackSubscribed', lateAudio, makePublication('microphone'), existingParticipant)
    })
    expect(result.current.streamAudioTrack).toBe(lateAudio)
  })
})

describe('useLiveKitRoom server-side removal callback', () => {
  const mountWithRemovalCallback = async () => {
    useRoomStore.setState({ state: 'CONNECTED' })
    const onRemoved = vi.fn()
    const view = renderHook(() => useLiveKitRoom(lkParams, { noiseSuppression: true, echoCancellation: true }, onRemoved))
    await act(async () => {
      await Promise.resolve()
    })
    const room = livekitMock.roomInstances[0]
    expect(room).toBeDefined()
    return { ...view, room, onRemoved }
  }

  it('calls onRemoved when the server removes the participant (PARTICIPANT_REMOVED)', async () => {
    const { room, onRemoved } = await mountWithRemovalCallback()

    act(() => {
      room.emit('disconnected', livekitMock.DisconnectReason.PARTICIPANT_REMOVED)
    })

    expect(onRemoved).toHaveBeenCalledTimes(1)
  })

  it('calls onRemoved when the room is closed server-side (ROOM_CLOSED)', async () => {
    const { room, onRemoved } = await mountWithRemovalCallback()

    act(() => {
      room.emit('disconnected', livekitMock.DisconnectReason.ROOM_CLOSED)
    })

    expect(onRemoved).toHaveBeenCalledTimes(1)
  })

  it('does not call onRemoved for a client-initiated disconnect', async () => {
    const { room, onRemoved } = await mountWithRemovalCallback()

    act(() => {
      room.emit('disconnected', livekitMock.DisconnectReason.CLIENT_INITIATED)
    })

    expect(onRemoved).not.toHaveBeenCalled()
  })

  it('does not call onRemoved when no reason is reported', async () => {
    const { room, onRemoved } = await mountWithRemovalCallback()

    act(() => {
      room.emit('disconnected')
    })

    expect(onRemoved).not.toHaveBeenCalled()
  })

  it('keeps the latest onRemoved callback (no stale closure from connect)', async () => {
    useRoomStore.setState({ state: 'CONNECTED' })
    const first = vi.fn()
    const second = vi.fn()
    const { rerender } = renderHook(
      ({ cb }: { cb: (reason: number) => void }) => useLiveKitRoom(lkParams, { noiseSuppression: true, echoCancellation: true }, cb),
      { initialProps: { cb: first } },
    )
    await act(async () => {
      await Promise.resolve()
    })
    rerender({ cb: second })

    const room = livekitMock.roomInstances[0]
    act(() => {
      room.emit('disconnected', livekitMock.DisconnectReason.ROOM_CLOSED)
    })

    expect(first).not.toHaveBeenCalled()
    expect(second).toHaveBeenCalledTimes(1)
  })
})

// Routing of RoomEvent.Disconnected by reason. The short-TTL experiment
// (specs/contracts/livekit.md) observed that livekit-client emits Disconnected
// without a reason once its built-in reconnect policy is exhausted, so an
// absent reason must reach the auto-rejoin callback.
describe('useLiveKitRoom unrecoverable disconnect callback', () => {
  const mountWithDisconnectCallbacks = async () => {
    useRoomStore.setState({ state: 'CONNECTED' })
    const onRemoved = vi.fn()
    const onUnrecoverableDisconnect = vi.fn()
    const view = renderHook(() =>
      useLiveKitRoom(
        lkParams,
        { noiseSuppression: true, echoCancellation: true },
        onRemoved,
        onUnrecoverableDisconnect,
      ),
    )
    await act(async () => {
      await Promise.resolve()
    })
    const room = livekitMock.roomInstances[0]
    expect(room).toBeDefined()
    return { ...view, room, onRemoved, onUnrecoverableDisconnect }
  }

  it('calls onUnrecoverableDisconnect when no reason is reported (reconnect policy exhausted)', async () => {
    const { room, onUnrecoverableDisconnect, onRemoved } = await mountWithDisconnectCallbacks()

    act(() => {
      room.emit('disconnected')
    })

    expect(onUnrecoverableDisconnect).toHaveBeenCalledTimes(1)
    expect(onUnrecoverableDisconnect).toHaveBeenCalledWith(undefined)
    expect(onRemoved).not.toHaveBeenCalled()
  })

  it.each([
    ['SERVER_SHUTDOWN', 'SERVER_SHUTDOWN'],
    ['ROOM_DELETED', 'ROOM_DELETED'],
    ['JOIN_FAILURE', 'JOIN_FAILURE'],
    ['USER_REJECTED', 'USER_REJECTED'],
    ['UNKNOWN_REASON', 'UNKNOWN_REASON'],
    ['CONNECTION_TIMEOUT', 'CONNECTION_TIMEOUT'],
    ['MEDIA_FAILURE', 'MEDIA_FAILURE'],
  ] as const)('calls onUnrecoverableDisconnect for %s', async (_name, key) => {
    const { room, onUnrecoverableDisconnect, onRemoved } = await mountWithDisconnectCallbacks()
    const reason = livekitMock.DisconnectReason[key]

    act(() => {
      room.emit('disconnected', reason)
    })

    expect(onUnrecoverableDisconnect).toHaveBeenCalledTimes(1)
    expect(onUnrecoverableDisconnect).toHaveBeenCalledWith(reason)
    expect(onRemoved).not.toHaveBeenCalled()
  })

  it.each(['CLIENT_INITIATED', 'DUPLICATE_IDENTITY'] as const)(
    'does not call onUnrecoverableDisconnect for %s',
    async (key) => {
      const { room, onUnrecoverableDisconnect } = await mountWithDisconnectCallbacks()

      act(() => {
        room.emit('disconnected', livekitMock.DisconnectReason[key])
      })

      expect(onUnrecoverableDisconnect).not.toHaveBeenCalled()
    },
  )

  it.each(['PARTICIPANT_REMOVED', 'ROOM_CLOSED'] as const)(
    'routes %s to onRemoved only, never to auto-rejoin',
    async (key) => {
      const { room, onRemoved, onUnrecoverableDisconnect } = await mountWithDisconnectCallbacks()

      act(() => {
        room.emit('disconnected', livekitMock.DisconnectReason[key])
      })

      expect(onRemoved).toHaveBeenCalledTimes(1)
      expect(onUnrecoverableDisconnect).not.toHaveBeenCalled()
    },
  )

  it('reconnects with fresh params after an unrecoverable disconnect without remounting', async () => {
    useRoomStore.setState({ state: 'CONNECTED' })
    const onUnrecoverableDisconnect = vi.fn()
    const { rerender } = renderHook(
      ({ params }: { params: { url: string; token: string; room_id: string } }) =>
        useLiveKitRoom(
          params,
          { noiseSuppression: true, echoCancellation: true },
          undefined,
          onUnrecoverableDisconnect,
        ),
      { initialProps: { params: lkParams } },
    )
    await act(async () => {
      await Promise.resolve()
    })
    expect(livekitMock.roomInstances).toHaveLength(1)
    const firstRoom = livekitMock.roomInstances[0]

    act(() => {
      firstRoom.emit('disconnected')
    })
    expect(onUnrecoverableDisconnect).toHaveBeenCalledTimes(1)

    // handleAutoRejoin passes fresh LiveKit params; the hook connects again
    // by itself — no remount, no page reload.
    rerender({ params: { ...lkParams, token: 'lk-token-fresh' } })
    await act(async () => {
      await Promise.resolve()
    })

    expect(livekitMock.roomInstances).toHaveLength(2)
    expect(livekitMock.roomInstances[1].connected).toBe(true)
  })

  it('keeps the latest onUnrecoverableDisconnect callback (ref pattern, no stale closure)', async () => {
    useRoomStore.setState({ state: 'CONNECTED' })
    const first = vi.fn()
    const second = vi.fn()
    const { rerender } = renderHook(
      ({ cb }: { cb: (reason?: number) => void }) =>
        useLiveKitRoom(
          lkParams,
          { noiseSuppression: true, echoCancellation: true },
          undefined,
          cb,
        ),
      { initialProps: { cb: first } },
    )
    await act(async () => {
      await Promise.resolve()
    })
    rerender({ cb: second })

    const room = livekitMock.roomInstances[0]
    act(() => {
      room.emit('disconnected')
    })

    expect(first).not.toHaveBeenCalled()
    expect(second).toHaveBeenCalledTimes(1)
  })
})

// liveConnected is the room store's mirror of the actual transport state; the
// auto-rejoin loop in useSessionActions waits on it, so connect success and
// connect failure must both be published (a failed connect never emits
// RoomEvent.Disconnected).
describe('useLiveKitRoom liveConnected publication', () => {
  it('sets liveConnected after a successful connect and clears it on disconnect', async () => {
    const { room } = await mountConnected()
    expect(useRoomStore.getState().liveConnected).toBe(true)

    act(() => {
      room.emit('disconnected', livekitMock.DisconnectReason.CLIENT_INITIATED)
    })
    expect(useRoomStore.getState().liveConnected).toBe(false)
  })

  it('clears liveConnected when connect fails so the rejoin loop can retry', async () => {
    const roomPrototype = (livekit.Room as unknown as {
      prototype: { connect: () => Promise<void> }
    }).prototype
    const originalConnect = roomPrototype.connect
    roomPrototype.connect = vi.fn().mockRejectedValue(new Error('LiveKit unreachable'))

    try {
      useRoomStore.setState({ state: 'CONNECTED' })
      renderHook(() => useLiveKitRoom(lkParams))
      await act(async () => {
        await Promise.resolve()
      })
      expect(useRoomStore.getState().liveConnected).toBe(false)
    } finally {
      roomPrototype.connect = originalConnect
    }
  })
})

it('selects current and future tracks again after reconnect and changes voice volume in place', async () => {
  initListening({}, false, true)
  const video = { setSubscribed: vi.fn() }
  const voice = { source: 'microphone', setSubscribed: vi.fn() }
  const ingress = makeParticipant(STREAM_IDENTITY_PREFIX + 'r', 'OBS', [video])
  const person = makeParticipant('person', 'Person', [voice])
  livekitMock.seedRemoteParticipants.push(ingress, person)
  const { room } = await mountConnected()
  expect(video.setSubscribed).toHaveBeenLastCalledWith(false)
  expect(voice.setSubscribed).toHaveBeenLastCalledWith(true)
  const track = makeTrack('audio')
  act(() => room.emit('trackSubscribed', track, voice, person))
  act(() => setPerson('person', { volume: 42 }))
  expect(track.attach.mock.results[0].value.volume).toBe(0.42)
  act(() => useListening.setState({ playing: false }))
  expect(video.setSubscribed).toHaveBeenLastCalledWith(true)
  act(() => useListening.setState({ playing: true, deaf: true }))
  expect(track.attach.mock.results[0].value.volume).toBe(0)
  expect(track.attach).toHaveBeenCalledTimes(1)
  act(() => room.emit('reconnected'))
  expect(video.setSubscribed).toHaveBeenLastCalledWith(false)
  const audio = { setSubscribed: vi.fn() }
  act(() => room.emit('trackPublished', audio, ingress))
  expect(audio.setSubscribed).toHaveBeenCalledWith(false)
  expect(livekitMock.roomInstances).toHaveLength(1)
})

it('restores reception after a muted video track or a disconnected source returns', async () => {
  const { room, result } = await mountConnected()
  const track = makeTrack('video')
  const participant = streamParticipant()
  const pub = { ...makePublication('camera'), track }
  act(() => room.emit('trackSubscribed', track, pub, participant))
  act(() => room.emit('trackMuted', { ...pub, isMuted: true }, participant))
  expect(result.current.streamTrack).toBeNull()
  act(() => room.emit('trackUnmuted', { ...pub, isMuted: false }, participant))
  expect(result.current.streamTrack).toBe(track)
  act(() => room.emit('participantDisconnected', participant))
  expect(useStreamStore.getState().state).toBe('FAILED')
  act(() => room.emit('participantConnected', participant))
  expect(useStreamStore.getState().state).toBe('LIVE')
  expect(result.current.streamTrack).toBeNull()
  act(() => room.emit('trackSubscribed', track, pub, participant))
  expect(result.current.streamTrack).toBe(track)
})
