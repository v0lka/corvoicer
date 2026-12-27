import { create } from 'zustand'

import { useParticipantStore } from '../stores/participantStore'
import { useListening, defaultPerson } from '../stores/listening'
import { useRoomStore } from '../stores/roomStore'
import { usePreferences } from '../stores/preferences'
import type { ChatMessage } from '../types'
import { speakable, spokenText } from '../utils/chatText'

type Consent = 'off' | 'selected' | 'all'
interface SpeechSettings {
  consent: Consent
  people: Set<string>
  language: string
  voice: string
  rate: number
  names: boolean
  error: 'blocked' | 'missing' | 'unavailable' | null
  speaker: string | null
}
function defaults(): SpeechSettings {
  return {
    consent: 'off',
    people: new Set(),
    language: usePreferences.getState().language,
    voice: '',
    rate: 1,
    names: false,
    error: null,
    speaker: null,
  }
}

export const useSpeech = create<SpeechSettings>(defaults)

export function localVoices() {
  return window.speechSynthesis?.getVoices().filter((v) => v.localService === true) ?? []
}
export function selectedVoice() {
  const { voice, language } = useSpeech.getState()
  return localVoices().find(
    (v) => v.lang.toLowerCase().split(/[-_]/)[0] === language && (!voice || v.voiceURI === voice)
  )
}

interface Item {
  id?: string
  author: string
  text: string
  received: number
  kind: 'auto' | 'manual' | 'test'
}
let waiting: Item[] = []
let current: Item | undefined
const last = new Map<string, number>()
let timer: ReturnType<typeof setTimeout> | undefined
let deadline: ReturnType<typeof setTimeout> | undefined

function gain(item: Item) {
  const mix = useListening.getState()
  const profile = usePreferences.getState()[mix.mode]
  if (item.kind === 'test') return profile.speech / 100
  const person = mix.people.get(item.author) ?? defaultPerson
  return mix.deaf || person.muted ? 0 : (profile.speech * person.volume) / 10000
}

function allowed(item: Item) {
  if (!gain(item)) return false
  if (item.kind === 'test') return true
  const room = useRoomStore.getState()
  const p = useParticipantStore.getState().participants.get(item.author)
  if (!room.liveConnected || room.reconnecting || !p || p.isMutedByOwner) return false
  if (item.kind === 'manual') return true
  const { people, consent } = useSpeech.getState()
  return !p.isLocal && (consent === 'all' || (consent === 'selected' && people.has(item.author)))
}

function finish(cancel = false) {
  clearTimeout(deadline)
  if (!current) return
  current = undefined
  if (cancel) window.speechSynthesis?.cancel()
  useSpeech.setState({ speaker: null })
}
export function cancelMessageSpeech(msg: ChatMessage) {
  const match = (item: Item) => item.author === msg.author_id && item.id === msg.client_message_id
  waiting = waiting.filter((item) => !match(item))
  if (current && match(current)) skipSpeech()
}

export function clearSpeech() {
  clearTimeout(timer)
  waiting = []
  finish(true)
}
export function disableSpeech() {
  clearSpeech()
  useSpeech.setState({ consent: 'off', people: new Set(), error: null })
}
export function skipSpeech() {
  finish(true)
  pump()
}

function fail(error: SpeechSettings['error']) {
  clearSpeech()
  useSpeech.setState({ error })
}

function start(item: Item) {
  const voice = selectedVoice()
  if (!voice || typeof SpeechSynthesisUtterance === 'undefined') {
    fail('missing')
    return
  }
  const settings = useSpeech.getState()
  const participant = useParticipantStore.getState().participants.get(item.author)
  const name = participant?.displayName ?? ''
  const prefix = settings.names && name ? spokenText(name) + '. ' : ''
  const utterance = new SpeechSynthesisUtterance(prefix + item.text)
  utterance.voice = voice
  utterance.lang = voice.lang
  utterance.rate = settings.rate
  utterance.volume = gain(item)
  current = item
  if (item.kind !== 'test') last.set(item.author, performance.now())
  useSpeech.setState({ speaker: name || null, error: null })
  utterance.onend = () => {
    if (current !== item) return
    finish()
    pump()
  }
  utterance.onerror = () => {
    if (current === item) fail('blocked')
  }
  // Some engines never signal rejection. Do not accumulate a backlog.
  deadline = setTimeout(() => fail('blocked'), 4000)
  utterance.onstart = () => {
    if (current !== item) return
    clearTimeout(deadline)
    deadline = setTimeout(() => fail('blocked'), 45000)
  }
  try {
    window.speechSynthesis.speak(utterance)
  } catch {
    fail('blocked')
  }
}

function pump() {
  clearTimeout(timer)
  const now = performance.now()
  const ttl = useListening.getState().mode === 'cinema' ? 15000 : 5000
  waiting = waiting.filter((item) => allowed(item) && now - item.received <= ttl)
  if (current || !waiting.length) return
  const delay = (item: Item) => (last.get(item.author) ?? -Infinity) + 2000 - now
  const index = waiting.findIndex((item) => delay(item) <= 0)
  if (index < 0) {
    timer = setTimeout(pump, Math.ceil(Math.min(...waiting.map(delay))))
    return
  }
  start(waiting.splice(index, 1)[0])
}

export function requestSpeech(msg: ChatMessage, manual = false, received = performance.now()) {
  if (!speakable(msg.text)) return false
  const item: Item = {
    author: msg.author_id,
    id: msg.client_message_id,
    text: spokenText(msg.text),
    received,
    kind: manual ? 'manual' : 'auto',
  }
  if (!allowed(item)) {
    if (manual) useSpeech.setState({ error: 'unavailable' })
    return false
  }
  if (!selectedVoice()) {
    fail('missing')
    return false
  }
  waiting = waiting.filter((other) => other.author !== item.author)
  if (waiting.length >= 3) waiting.shift()
  waiting.push(item)
  pump()
  return true
}

export function testSpeech() {
  clearSpeech()
  const text = useSpeech.getState().language === 'ru' ? 'Проверка озвучки' : 'Voice test'
  const item: Item = { kind: 'test', author: '', received: performance.now(), text }
  if (!gain(item)) return fail('unavailable')
  start(item)
}

// Single room-scoped owner of the browser synthesizer. A profile change,
// moderation or disconnect is observed even with the chat panel closed.
export function bindSpeech() {
  const reconcile = () => {
    waiting = waiting.filter(allowed)
    if (current && !allowed(current)) finish(true)
    pump()
  }
  const off = [
    useListening.subscribe(reconcile),
    useParticipantStore.subscribe(reconcile),
    usePreferences.subscribe(reconcile),
    useSpeech.subscribe((s, prev) => {
      if (s.consent !== prev.consent || s.people !== prev.people) reconcile()
    }),
    useRoomStore.subscribe((s, prev) => {
      if (s.state === 'NOT_CONNECTED' || s.roomId !== prev.roomId) {
        clearSpeech()
        last.clear()
        useSpeech.setState(defaults())
      } else if (!s.liveConnected || s.reconnecting) clearSpeech()
    }),
  ]
  return () => {
    off.forEach((stop) => stop())
    clearSpeech()
    last.clear()
    useSpeech.setState(defaults())
  }
}
