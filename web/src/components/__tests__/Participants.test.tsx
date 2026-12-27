import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { DelegationContext } from '../../hooks/useDelegation'
import { Participants } from '../Participants'
import { useRoomStore } from '../../stores/roomStore'
import { useParticipantStore } from '../../stores/participantStore'
import { api } from '../../services/api'
import { logger } from '../../utils/logger'

vi.mock('../../services/api', () => ({
  api: {
    muteParticipant: vi.fn(),
    kickParticipant: vi.fn(),
  },
}))

vi.mock('../../utils/logger', () => ({
  logger: {
    error: vi.fn(),
    warn: vi.fn(),
    debug: vi.fn(),
  },
}))

const setRoom = (role: 'owner' | 'member') => {
  useRoomStore.setState({
    state: 'CONNECTED',
    roomId: 'room-1',
    participantId: 'local-1',
    role,
  })
}

const seedParticipants = () => {
  useParticipantStore.setState({
    participants: new Map([
      [
        'local-1',
        {
          identity: 'local-1',
          displayName: 'Alice',
          isSpeaking: false,
          isLocal: true,
          isMutedByOwner: false,
        },
      ],
      [
        'member-1',
        {
          identity: 'member-1',
          displayName: 'Bob',
          isSpeaking: false,
          isLocal: false,
          isMutedByOwner: false,
        },
      ],
    ]),
  })
}

beforeEach(() => {
  vi.resetAllMocks()
  seedParticipants()
})

describe('Participants', () => {
  it('shows the kick button only for non-local participants to the owner', () => {
    setRoom('owner')
    render(<Participants />)

    // Local participant "Alice" gets no kick button; remote "Bob" gets one.
    expect(screen.getAllByRole('group', { name: /Participant actions/ })).toHaveLength(1)
    expect(screen.getByRole('button', { name: 'Kick participant Bob' })).toBeTruthy()
  })

  it('hides the kick and mute buttons from non-owner members', () => {
    setRoom('member')
    render(<Participants />)

    expect(screen.queryByRole('button', { name: /Kick participant/ })).toBeNull()
    expect(screen.queryByRole('button', { name: /Mute voice and speech/ })).toBeNull()
  })

  it('names the target in moderation hints and updates the action after muting', async () => {
    setRoom('owner')
    vi.mocked(api.muteParticipant).mockResolvedValue({ ok: true })
    render(<Participants />)
    const group = within(screen.getByRole('group', { name: 'Participant actions · Bob' }))
    const mute = group.getByRole('button', { name: 'Mute voice and speech · Bob' })
    fireEvent.focus(mute)
    expect(screen.getByRole('tooltip').textContent).toBe('Mute voice and speech · Bob')
    fireEvent.click(mute)
    expect(api.muteParticipant).toHaveBeenCalledWith('room-1', 'member-1', true, 'local-1')
    expect(await group.findByRole('button', { name: 'Allow voice and speech · Bob' })).toBeTruthy()
  })

  it('keeps handoff disabled while occupied and asks for confirmation before offering', () => {
    setRoom('owner')
    const change = vi.fn()
    const panel = (occupied: boolean) => (
      <DelegationContext.Provider
        value={{
          busy: false,
          failed: false,
          change,
          view: {
            state: 'owner',
            version: 1,
            occupied,
            selected: false,
            can_broadcast: true,
            target_id: '',
            target_name: '',
            own_stream_id: '',
          },
        }}
      >
        <Participants />
      </DelegationContext.Provider>
    )
    const { rerender } = render(panel(true))
    const button = screen.getByRole('button', { name: 'Offer broadcast to Bob' })
    expect(button.matches(':disabled')).toBe(true)
    fireEvent.pointerEnter(button)
    expect(screen.getByRole('tooltip').textContent).toBe('Stop the broadcast first')
    rerender(panel(false))
    fireEvent.click(button)
    expect(change).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Send offer' }))
    expect(change).toHaveBeenCalledWith('offer', 'member-1')
  })

  it('calls api.kickParticipant with the room, target and requester session id', async () => {
    setRoom('owner')
    vi.mocked(api.kickParticipant).mockResolvedValue({ kicked: true })
    render(<Participants />)

    fireEvent.click(screen.getByRole('button', { name: 'Kick participant Bob' }))
    expect(api.kickParticipant).not.toHaveBeenCalled()
    expect(screen.getByText('Remove Bob?')).toBeTruthy()
    fireEvent.click(screen.getByText('Confirm removal'))

    await waitFor(() => {
      expect(api.kickParticipant).toHaveBeenCalledWith('room-1', 'member-1', 'local-1')
    })
  })

  it('logs and swallows a failed kick without removing the participant', async () => {
    setRoom('owner')
    vi.mocked(api.kickParticipant).mockRejectedValue(new Error('Kick failed'))
    render(<Participants />)

    fireEvent.click(screen.getByRole('button', { name: 'Kick participant Bob' }))
    expect(api.kickParticipant).not.toHaveBeenCalled()
    expect(screen.getByText('Remove Bob?')).toBeTruthy()
    fireEvent.click(screen.getByText('Confirm removal'))

    await waitFor(() => {
      expect(api.kickParticipant).toHaveBeenCalled()
    })
    expect(logger.error).toHaveBeenCalled()
    // The list is driven by LiveKit events, so a failed call leaves it intact.
    expect(screen.getByText('Bob')).toBeTruthy()
  })
})
