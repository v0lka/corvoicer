import { create } from 'zustand'

import type { RoomInfo, RoomMode } from '../types'
import type { Participant } from './participantStore'
import { usePreferences, type Profile } from './preferences'

interface Person {
  volume: number
  muted: boolean
}
interface Listening {
  name: string
  mode: RoomMode
  expires: string
  playing: boolean
  streamMuted: boolean
  deaf: boolean
  people: Map<string, Person>
  attempt: number
  ownerMuted: boolean
}

export const defaultPerson = { volume: 100, muted: false }

export function initListening(
  room: Pick<RoomInfo, 'name' | 'mode' | 'expires_at'> & { muted_by_owner?: boolean } = {},
  owner = false,
  playing = false
) {
  useListening.setState({
    name: room.name ?? '',
    mode: room.mode ?? 'stream',
    expires: room.expires_at ?? '',
    playing: room.mode !== 'cinema' && playing,
    streamMuted: owner,
    deaf: false,
    people: new Map(),
    attempt: 0,
    ownerMuted: room.muted_by_owner ?? false,
  })
}

export const useListening = create<Listening>(() => ({
  name: '',
  mode: 'stream',
  expires: '',
  playing: false,
  streamMuted: false,
  deaf: false,
  people: new Map(),
  attempt: 0,
  ownerMuted: false,
}))

export function setPerson(id: string, changes: Partial<Person>) {
  useListening.setState(({ people }) => ({
    people: new Map(people).set(id, { ...(people.get(id) ?? defaultPerson), ...changes }),
  }))
}

export function useProfile() {
  const mode = useListening((s) => s.mode)
  return usePreferences((s) => s[mode])
}

export function voiceGain(id: string, mix = useListening.getState(), levels = usePreferences.getState()[mix.mode]) {
  const person = mix.people.get(id) ?? defaultPerson
  return mix.deaf || person.muted ? 0 : (levels.voices * person.volume) / 10000
}

export function ducking(mix: Listening, levels: Profile, participants: Map<string, Participant>) {
  if (!levels.duck || mix.playing || mix.streamMuted) return false
  return Array.from(participants.values()).some(
    (p) => !p.isLocal && !p.isMutedByOwner && p.isSpeaking && voiceGain(p.identity, mix, levels) > 0
  )
}
