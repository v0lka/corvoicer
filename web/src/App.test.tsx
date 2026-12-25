import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import App from './App'
import { useRoomStore } from './stores/roomStore'
import { useStreamStore } from './stores/streamStore'

const {
  copyInviteMock,
  copyInviteLinkMock,
  handleRemovedMock,
  handleAutoRejoinMock,
  useLiveKitRoomMock,
} = vi.hoisted(() => {
  const useLiveKitRoomMock = vi.fn()
  useLiveKitRoomMock.mockReturnValue({ room: null, streamTrack: null, streamAudioTrack: null })
  return {
    copyInviteMock: vi.fn(),
    copyInviteLinkMock: vi.fn(),
    handleRemovedMock: vi.fn(),
    handleAutoRejoinMock: vi.fn(),
    useLiveKitRoomMock,
  }
})

vi.mock('./hooks/useSessionActions', () => ({
  useSessionActions: () => ({
    displayName: 'Alice',
    setDisplayName: vi.fn(),
    inviteToken: '',
    setInviteToken: vi.fn(),
    showJoin: false,
    setShowJoin: vi.fn(),
    adminToken: '',
    setAdminToken: vi.fn(),
    adminUnlocked: false,
    showAdminInput: false,
    setShowAdminInput: vi.fn(),
    adminError: '',
    sessionError: '',
    notice: '',
    createRoom: vi.fn(),
    joinRoom: vi.fn(),
    unlockAdmin: vi.fn(),
    leaveRoom: vi.fn(),
    closeRoom: vi.fn(),
    handleRemoved: handleRemovedMock,
    handleAutoRejoin: handleAutoRejoinMock,
    copyInvite: copyInviteMock,
    copied: false,
    copyInviteLink: copyInviteLinkMock,
    copiedLink: false,
  }),
}))

vi.mock('./hooks/useLiveKitRoom', () => ({
  useLiveKitRoom: useLiveKitRoomMock,
}))

vi.mock('./hooks/useAudioDevices', () => ({
  useAudioDevices: () => ({
    inputDevices: [],
    selectedDeviceId: null,
    permissionState: 'prompt',
    isLoading: false,
    selectDevice: vi.fn(),
    requestPermission: vi.fn(),
  }),
}))

vi.mock('./hooks/useVoiceChat', () => ({
  useVoiceChat: () => ({
    micEnabled: false,
    isMutedByOwner: false,
    toggleMic: vi.fn(),
    noiseSuppression: true,
    echoCancellation: true,
    setNoiseSuppression: vi.fn(),
    setEchoCancellation: vi.fn(),
  }),
}))

vi.mock('./hooks/useChat', () => ({
  useChat: () => ({
    sendMessage: vi.fn(),
    loadHistory: vi.fn(),
    loadingHistory: false,
    loadOlder: vi.fn(),
    loadingOlder: false,
  }),
}))

vi.mock('./hooks/useChatActions', () => ({ useChatActions: () => ({ sendChat: vi.fn() }) }))

vi.mock('./hooks/useStreamActions', () => ({
  useStreamActions: () => ({ startStream: vi.fn(), stopStream: vi.fn() }),
}))

vi.mock('./hooks/useSessionRestore', () => ({
  useSessionRestore: () => ({ isRestoringSession: false }),
}))

beforeEach(() => {
  vi.clearAllMocks()
  window.history.replaceState(null, '', '/')
  useStreamStore.setState({ state: 'IDLE', error: null, whipInfo: null, streamSessionId: null })
  useRoomStore.setState({
    state: 'CONNECTED',
    roomId: 'room-1',
    participantId: 'participant-1',
    role: 'owner',
    inviteToken: 'invite-1',
    reconnecting: false,
  })
})

afterEach(() => {
  useRoomStore.getState().reset()
})

describe('App invite block', () => {
  it('shows the raw invite token and wires the copy actions', () => {
    render(<App />)

    expect(screen.getByText('invite-1')).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: 'Copy' }))
    expect(copyInviteMock).toHaveBeenCalledTimes(1)

    fireEvent.click(screen.getByRole('button', { name: 'Copy invite link' }))
    expect(copyInviteLinkMock).toHaveBeenCalledTimes(1)
  })
})

describe('App auto-rejoin wiring', () => {
  it('passes handleRemoved and handleAutoRejoin as the disconnect callbacks of useLiveKitRoom', () => {
    render(<App />)

    const args = useLiveKitRoomMock.mock.calls.at(-1)
    expect(args).toBeDefined()
    // useLiveKitRoom(params, audioProcessing, onRemoved, onUnrecoverableDisconnect)
    expect(args?.[2]).toBe(handleRemovedMock)
    expect(args?.[3]).toBe(handleAutoRejoinMock)
  })
})
