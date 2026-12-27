import { fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import App from './App'
import { loadSessionFromStorage, useRoomStore } from './stores/roomStore'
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
    selectedDeviceId: '',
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

it('groups voice, sound and utility actions and keeps push-to-talk beside the microphone', () => {
  useRoomStore.setState({ liveConnected: true })
  render(<App />)
  const group = (name: string) => within(screen.getByRole('group', { name }))
  const voice = group('Voice chat')
  const audio = group('Audio settings')
  const tools = group('Shortcuts and connection')
  expect(voice.getByRole('button', { name: 'Microphone' })).toBeTruthy()
  expect(voice.getByRole('button', { name: 'Deafen & mute mic' })).toBeTruthy()
  expect(audio.getByRole('button', { name: 'Mixer' })).toBeTruthy()
  expect(audio.getByRole('button', { name: 'Audio' })).toBeTruthy()
  expect(audio.getByRole('button', { name: 'Speech' })).toBeTruthy()
  expect(tools.getByRole('button', { name: /Connection details/ })).toBeTruthy()
  expect(group('Room details').getByText(/Others in room/)).toBeTruthy()
  expect(group('Broadcast').getByText('Checking broadcast rights…')).toBeTruthy()

  fireEvent.click(tools.getByRole('button', { name: 'Shortcuts' }))
  fireEvent.click(screen.getByLabelText('Push to talk'))
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(voice.getByRole('button', { name: /Hold to talk/ }).matches(':enabled')).toBe(true)
  expect(voice.getByRole('button', { name: /push-to-talk mode/ }).matches(':disabled')).toBe(true)
})

it('keeps only the microphone toggle on the toolbar and moves input settings into Audio', () => {
  useRoomStore.setState({ liveConnected: true })
  render(<App />)
  expect(screen.getByRole('button', { name: 'Microphone', pressed: false })).toBeTruthy()
  expect(screen.queryByRole('combobox', { name: 'Microphone' })).toBeNull()
  expect(screen.queryByText('Noise suppression')).toBeNull()
  expect(screen.queryByText('Echo cancellation')).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: 'Audio' }))
  expect(screen.getByRole('combobox', { name: 'Microphone' }).matches(':disabled')).toBe(true)
  expect(screen.getByRole('checkbox', { name: 'Noise suppression' })).toBeTruthy()
  expect(screen.getByRole('checkbox', { name: 'Echo cancellation' })).toBeTruthy()
})

it('groups header actions and keeps room closure separate from leaving', () => {
  render(<App />)
  const header = within(screen.getByRole('banner'))
  const group = (name: string) => within(header.getByRole('group', { name }))
  expect(group('My view').getByRole('button', { name: 'Playing' })).toBeTruthy()
  expect(group('Display and settings').getByRole('button', { name: 'Settings' })).toBeTruthy()
  const exit = group('Exit options')
  expect(exit.getByRole('button', { name: 'Leave' }).textContent).toBe('Leave')
  fireEvent.click(exit.getByRole('button', { name: 'Close for everyone' }))
  expect(screen.getByRole('dialog', { name: 'Close for everyone' })).toBeTruthy()
  expect(screen.getByRole('button', { name: 'Confirm closure' })).toBeTruthy()
})

it('saves only confirmed view changes in the current Stream session', () => {
  useRoomStore.getState().setRoomInfo('room-1', 'participant-1', 'owner')
  render(<App />)
  const click = (name: string) => fireEvent.click(screen.getByRole('button', { name }))
  expect(loadSessionFromStorage()?.playing).toBe(false)
  click('Playing')
  expect(loadSessionFromStorage()?.playing).toBe(true)
  click('Watching')
  click('Cancel')
  expect(loadSessionFromStorage()?.playing).toBe(true)
  click('Watching')
  click('Video only')
  expect(loadSessionFromStorage()?.playing).toBe(false)
})

it('keeps the viewer header free of owner actions', () => {
  useRoomStore.setState({ role: 'member', inviteToken: null })
  render(<App />)
  const header = within(screen.getByRole('banner'))
  expect(header.queryByRole('group', { name: 'Invitations' })).toBeNull()
  expect(header.queryByRole('button', { name: 'Close for everyone' })).toBeNull()
  expect(header.getByRole('button', { name: 'Leave' })).toBeTruthy()
})

describe('App invite block', () => {
  it('copies a link and reveals the raw code only on request', () => {
    render(<App />)

    expect(screen.queryByDisplayValue('invite-1')).toBeNull()
    const invitations = within(screen.getByRole('group', { name: 'Invitations' }))
    const invite = invitations.getByRole('button', { name: 'Invite' })
    fireEvent.focus(invite)
    expect(screen.getByRole('tooltip').textContent).toBe('Copy invite link')
    fireEvent.click(invite)
    expect(copyInviteLinkMock).toHaveBeenCalledTimes(1)
    fireEvent.click(invitations.getByRole('button', { name: 'Guest invitation' }))
    expect(screen.getByDisplayValue('invite-1')).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: 'Copy code' }))
    expect(copyInviteMock).toHaveBeenCalledTimes(1)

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
