import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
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
        { identity: 'local-1', displayName: 'Alice', isSpeaking: false, isLocal: true, isMutedByOwner: false },
      ],
      [
        'member-1',
        { identity: 'member-1', displayName: 'Bob', isSpeaking: false, isLocal: false, isMutedByOwner: false },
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
    expect(screen.getAllByTitle('Kick participant')).toHaveLength(1)
    expect(screen.getByTitle('Kick participant')).toBeTruthy()
  })

  it('hides the kick and mute buttons from non-owner members', () => {
    setRoom('member')
    render(<Participants />)

    expect(screen.queryByTitle('Kick participant')).toBeNull()
    expect(screen.queryByTitle('Mute participant')).toBeNull()
  })

  it('calls api.kickParticipant with the room, target and requester session id', async () => {
    setRoom('owner')
    vi.mocked(api.kickParticipant).mockResolvedValue({ kicked: true })
    render(<Participants />)

    fireEvent.click(screen.getByTitle('Kick participant'))

    await waitFor(() => {
      expect(api.kickParticipant).toHaveBeenCalledWith('room-1', 'member-1', 'local-1')
    })
  })

  it('logs and swallows a failed kick without removing the participant', async () => {
    setRoom('owner')
    vi.mocked(api.kickParticipant).mockRejectedValue(new Error('Kick failed'))
    render(<Participants />)

    fireEvent.click(screen.getByTitle('Kick participant'))

    await waitFor(() => {
      expect(api.kickParticipant).toHaveBeenCalled()
    })
    expect(logger.error).toHaveBeenCalled()
    // The list is driven by LiveKit events, so a failed call leaves it intact.
    expect(screen.getByText('Bob')).toBeTruthy()
  })
})
