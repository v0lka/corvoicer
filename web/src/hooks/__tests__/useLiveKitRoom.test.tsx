import { act, renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as livekit from 'livekit-client'
import { useParticipantStore } from '../../stores/participantStore'
import { useRoomStore } from '../../stores/roomStore'
import { useStreamStore } from '../../stores/streamStore'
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
}

interface FakeParticipantLike {
  identity: string
  name: string
  metadata?: string
  trackPublications: Map<string, unknown>
  on: () => void
}

const livekitMock = livekit as unknown as {
  roomInstances: FakeRoomHandle[]
  seedRemoteParticipants: FakeParticipantLike[]
}

const lkParams = { url: 'ws://livekit.test', token: 'lk-token', room_id: 'room-1' }

const makeParticipant = (identity: string, name: string): FakeParticipantLike => ({
  identity,
  name,
  metadata: undefined,
  trackPublications: new Map(),
  on: () => {},
})

const streamParticipant = () => makeParticipant('stream:room-1', 'OBS Ingress')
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
