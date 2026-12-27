import { useParticipantStore } from '../stores/participantStore'

type Channel = 'cinema' | 'delegation' | 'chat'

// Size the three background loops together for the worst case of a shared IP.
// At most 4 + 2 + 1.5 requests/s, leaving capacity for user commands.
export function cadence(channel: Channel, size: number, failures = 0) {
  const minimum = { cinema: 2000, delegation: 3000, chat: 4000 }[channel]
  const perPerson = { cinema: 250, delegation: 500, chat: 675 }[channel]
  return Math.min(60000, Math.max(minimum, size * perPerson) * 2 ** Math.min(failures, 4))
}

// A LiveKit hint may accelerate chat, but even a continuous burst must
// leave room for interactive commands on a shared connection.
export function hintFloor(size = useParticipantStore.getState().participants.size) {
  return Math.round(size * 400 * (1 + Math.random() * 0.15))
}

export function pollDelay(channel: Channel, failures: number) {
  const size = useParticipantStore.getState().participants.size
  const base = cadence(channel, size, failures)
  return Math.round(base * (1 + Math.random() * 0.15))
}

