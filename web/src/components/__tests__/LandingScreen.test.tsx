import { fireEvent, render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { LandingScreen } from '../LandingScreen'

const baseProps = {
  displayName: '',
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
  isRestoringSession: false,
  createRoom: vi.fn(),
  joinRoom: vi.fn(),
  unlockAdmin: vi.fn(),
}

const renderLanding = (overrides: Partial<typeof baseProps> = {}) =>
  render(<LandingScreen {...baseProps} {...overrides} />)

beforeEach(() => {
  vi.resetAllMocks()
})

describe('LandingScreen', () => {
  it('renders the session error in a role="alert" element', () => {
    renderLanding({ sessionError: 'Join room failed: Room is full' })

    expect(screen.getByRole('alert').textContent).toBe('Join room failed: Room is full')
  })

  it('does not render an alert without a session error', () => {
    renderLanding()

    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('renders the room-closed notice in a role="status" element', () => {
    renderLanding({ notice: 'The room was closed by the owner' })

    expect(screen.getByRole('status').textContent).toBe('The room was closed by the owner')
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('does not render a status element without a notice', () => {
    renderLanding()

    expect(screen.queryByRole('status')).toBeNull()
  })

  it('shows the restoring indicator instead of the form while restoring a session', () => {
    renderLanding({ isRestoringSession: true })

    expect(screen.getByText('Restoring session...')).toBeTruthy()
    expect(screen.queryByPlaceholderText('Your display name')).toBeNull()
    expect(screen.queryByRole('button', { name: 'I have an admin token' })).toBeNull()
  })

  it('enables Create Room only when the admin is unlocked and a display name is set', () => {
    const createRoom = vi.fn()
    const { rerender } = renderLanding({ adminUnlocked: true, displayName: '', createRoom })
    const button = () => screen.getByRole('button', { name: 'Create Room' }) as HTMLButtonElement

    expect(button().disabled).toBe(true)

    rerender(<LandingScreen {...baseProps} adminUnlocked={true} createRoom={createRoom} displayName="Alice" />)
    expect(button().disabled).toBe(false)

    fireEvent.click(button())
    expect(createRoom).toHaveBeenCalledTimes(1)
  })

  it('asks for the admin token and forwards the unlock action', () => {
    const unlockAdmin = vi.fn()
    const { rerender } = renderLanding({ showAdminInput: false })

    fireEvent.click(screen.getByRole('button', { name: 'I have an admin token' }))
    expect(baseProps.setShowAdminInput).toHaveBeenCalledWith(true)

    rerender(<LandingScreen {...baseProps} showAdminInput={true} adminToken="" unlockAdmin={unlockAdmin} />)
    const unlock = screen.getByRole('button', { name: 'Unlock' }) as HTMLButtonElement
    expect(unlock.disabled).toBe(true)

    rerender(<LandingScreen {...baseProps} showAdminInput={true} adminToken="secret" adminError="Invalid admin token" unlockAdmin={unlockAdmin} />)
    expect(unlock.disabled).toBe(false)
    expect(screen.getByText('Invalid admin token')).toBeTruthy()

    fireEvent.click(unlock)
    expect(unlockAdmin).toHaveBeenCalledTimes(1)
  })

  it('enables Join Room only when both the invite token and display name are set', () => {
    const joinRoom = vi.fn()
    const { rerender } = renderLanding({ showJoin: true, joinRoom })
    const join = () => screen.getByRole('button', { name: 'Join Room' }) as HTMLButtonElement

    expect(join().disabled).toBe(true)

    rerender(<LandingScreen {...baseProps} showJoin={true} joinRoom={joinRoom} inviteToken="invite-1" displayName="Bob" />)
    expect(join().disabled).toBe(false)

    fireEvent.click(join())
    expect(joinRoom).toHaveBeenCalledTimes(1)
  })

  it('opens the join form through setShowJoin', () => {
    renderLanding({ showJoin: false })

    fireEvent.click(screen.getByRole('button', { name: 'Join with Invite' }))
    expect(baseProps.setShowJoin).toHaveBeenCalledWith(true)
  })

  it('renders a prefilled invite token in the open join form', () => {
    renderLanding({ showJoin: true, inviteToken: 'invite-from-link', displayName: 'Bob' })

    const input = screen.getByPlaceholderText('Paste invite token') as HTMLInputElement
    expect(input.value).toBe('invite-from-link')
    expect((screen.getByRole('button', { name: 'Join Room' }) as HTMLButtonElement).disabled).toBe(false)
  })
})
