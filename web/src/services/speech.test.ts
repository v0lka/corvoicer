import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  cancelMessageSpeech,
  bindSpeech,
  requestSpeech,
  skipSpeech,
  useSpeech,
  testSpeech,
  disableSpeech,
} from './speech'
import { initListening, setPerson, useListening, voiceGain } from '../stores/listening'
import { useParticipantStore } from '../stores/participantStore'
import { useRoomStore } from '../stores/roomStore'
import { savePreferences } from '../stores/preferences'

class Utterance {
  constructor(public text: string) {}
  onstart?: () => void
  onerror?: () => void
  onend?: () => void
}
const local = { lang: 'en-US', voiceURI: 'local', localService: true }
const remote = { ...local, voiceURI: 'remote', localService: false }
const synth = {
  cancel: vi.fn(),
  getVoices: vi.fn(() => [remote, local]),
  speak: vi.fn((u: Utterance) => u.onstart?.()),
}
const row = (id: string, text = 'hello') => ({
  message_id: id,
  client_message_id: id,
  author_id: id,
  text,
  created_at: '',
})
const spoken = () => synth.speak.mock.calls.map(([u]) => u.text)
let dispose: () => void
beforeEach(() => {
  vi.useFakeTimers()
  vi.stubGlobal('SpeechSynthesisUtterance', Utterance)
  vi.stubGlobal('speechSynthesis', synth)
  initListening()
  savePreferences({ language: 'en' })
  useRoomStore.setState({
    state: 'CONNECTED',
    roomId: 'room',
    participantId: 'self',
    liveConnected: true,
    reconnecting: false,
  })
  useParticipantStore.getState().setParticipants(
    ['self', 'a', 'b', 'c', 'd', 'e'].map((identity) => ({
      identity,
      displayName: identity,
      isLocal: identity === 'self',
      isSpeaking: false,
      isMutedByOwner: false,
    }))
  )
  dispose = bindSpeech()
  useSpeech.setState({ language: 'en' })
})
afterEach(() => {
  dispose()
  vi.clearAllMocks()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})
describe('local speech', () => {
  it('reads all marked messages by default and respects Off across a reconnect until exit', () => {
    expect(useSpeech.getState().consent).toBe('all')
    expect(requestSpeech(row('a'))).toBe(true)
    expect(spoken()).toEqual(['hello'])
    disableSpeech()
    useRoomStore.setState({ reconnecting: true })
    useRoomStore.setState({ reconnecting: false })
    expect(requestSpeech(row('b'))).toBe(false)
    useRoomStore.getState().reset()
    expect(useSpeech.getState().consent).toBe('all')
  })
  it('drops withdrawn messages by author and client ID without reading the revision', () => {
    const a = row('a', 'first')
    const b = { ...row('b', 'second'), client_message_id: a.client_message_id }
    requestSpeech(a)
    requestSpeech(b)
    requestSpeech(row('c', 'third'))
    cancelMessageSpeech({ ...b, text: '', deleted: true })
    expect(useSpeech.getState().speaker).toBe('a')
    cancelMessageSpeech({ ...a, text: 'changed', edited: true })
    expect(spoken()).toEqual(['first', 'third'])
    expect(synth.cancel).toHaveBeenCalledOnce()
  })
  it('respects listener settings, suppresses self, permits manual play and only chooses local voices', () => {
    expect(requestSpeech(row('self'))).toBe(false)
    expect(requestSpeech(row('missing'))).toBe(false)
    disableSpeech()
    expect(requestSpeech(row('a'))).toBe(false)
    expect(requestSpeech(row('a', 'go ||hidden|| https://example.com'), true)).toBe(true)
    expect(spoken()).toEqual(['go'])
    expect(synth.speak.mock.calls[0][0]).toMatchObject({ voice: local })
    skipSpeech()
    useSpeech.setState({ consent: 'selected', people: new Set(['b']), names: true, rate: 1.5 })
    expect(requestSpeech(row('a'))).toBe(false)
    setPerson('b', { volume: 35 })
    requestSpeech(row('b'))
    expect(synth.speak.mock.calls[1][0]).toMatchObject({ text: 'b. hello', rate: 1.5, volume: 0.35 })
    expect(voiceGain('c')).toBe(1)
  })
  it('keeps three pending, replaces an author and ignores callbacks from cancelled audio', () => {
    for (const id of ['a', 'b', 'c', 'd', 'e', 'c']) requestSpeech(row(id, id))
    requestSpeech(row('c', 'new'))
    expect(spoken()).toEqual(['a'])
    skipSpeech()
    synth.speak.mock.calls[0][0].onend?.()
    expect(useSpeech.getState().speaker).toBe('d')
    skipSpeech()
    skipSpeech()
    skipSpeech()
    expect(spoken()).toEqual(['a', 'd', 'e', 'new'])
  })
  it('enforces two seconds between starts by the same person', () => {
    requestSpeech(row('a'))
    requestSpeech(row('a', 'old'))
    requestSpeech(row('a', 'new'))
    skipSpeech()
    vi.advanceTimersByTime(1999)
    expect(spoken()).toEqual(['hello'])
    vi.advanceTimersByTime(1)
    expect(spoken()).toEqual(['hello', 'new'])
  })
  it.each([
    ['stream', 5001, 1],
    ['cinema', 5001, 2],
    ['cinema', 15001, 1],
  ] as const)('expires waiting speech in %s at %i ms', (mode, delay, count) => {
    initListening({ mode })
    requestSpeech(row('a'))
    requestSpeech(row('b'))
    vi.advanceTimersByTime(delay)
    skipSpeech()
    expect(spoken()).toHaveLength(count)
  })
  it.each(['owner', 'local', 'removed', 'offline', 'deaf', 'exit', 'off'])(
    'interrupts active speech and drops queued requests on %s',
    (reason) => {
      requestSpeech(row('a'))
      requestSpeech(row('a', 'next'))
      if (reason === 'owner') useParticipantStore.getState().setMutedByOwner('a', true)
      if (reason === 'local') setPerson('a', { muted: true })
      if (reason === 'removed') useParticipantStore.getState().removeParticipant('a')
      if (reason === 'offline') useRoomStore.setState({ reconnecting: true })
      if (reason === 'deaf') useListening.setState({ deaf: true })
      if (reason === 'exit') useRoomStore.getState().reset()
      if (reason === 'off') disableSpeech()
      expect(synth.cancel).toHaveBeenCalledOnce()
      expect(useSpeech.getState().speaker).toBeNull()
      expect(requestSpeech(row('a'))).toBe(false)
      vi.advanceTimersByTime(3000)
      expect(spoken()).toEqual(['hello'])
    }
  )
  it('never falls back to a remote voice and surfaces playback failures', () => {
    synth.getVoices.mockReturnValueOnce([remote])
    testSpeech()
    expect(useSpeech.getState().error).toBe('missing')
    expect(spoken()).toEqual([])
    testSpeech()
    synth.speak.mock.calls[0][0].onerror?.()
    expect(useSpeech.getState().error).toBe('blocked')
  })
})
