import { create } from 'zustand'

export type Cue = 'join' | 'leave' | 'chat' | 'mention'
export interface Profile {
  stream: number
  voices: number
  speech: number
  alerts: number
  duck: boolean
  depth: number
  join: boolean
  leave: boolean
  mention: boolean
  chat: boolean
}

const defaultKeys = {
  mic: 'KeyM',
  deaf: 'KeyD',
  ptt: 'KeyP',
  chat: 'KeyC',
  fullscreen: 'KeyF',
  theater: 'KeyT',
  mute: 'KeyV',
  up: 'ArrowUp',
  down: 'ArrowDown',
  help: '?',
}
export type Command = keyof typeof defaultKeys
export const allowedKeys = [
  '',
  ...'ABCDEFGHIJKLMNOPQRSTUVWXYZ'.split('').map((l) => 'Key' + l),
  'ArrowUp',
  'ArrowDown',
  '?',
]
function cleanKeys(input?: Record<Command, string>) {
  const keys = { ...defaultKeys }
  if (!input) return keys
  const seen = new Set<string>()
  for (const command of Object.keys(defaultKeys) as Command[]) {
    const code = input[command]
    if (
      !allowedKeys.includes(code) ||
      (code && seen.has(code)) ||
      (code.startsWith('Arrow') && command !== 'up' && command !== 'down')
    )
      return defaultKeys
    keys[command] = code
    seen.add(code)
  }
  return keys
}

interface Preferences {
  autoTheater: boolean
  keys: Record<Command, string>
  language: 'ru' | 'en'
  font: number
  rememberedName: string
  stream: Profile
  cinema: Profile
}

export const preferencesKey = 'corvoicer.preferences.v1'

function profile(enabled: boolean, source?: Partial<Profile>): Profile {
  const values: Profile = {
    stream: 100,
    voices: 100,
    speech: 100,
    alerts: 60,
    depth: 40,
    duck: enabled,
    join: enabled,
    leave: enabled,
    chat: enabled,
    mention: enabled,
  }
  for (const key of ['stream', 'voices', 'speech', 'alerts', 'depth'] as const) {
    const n = source?.[key]
    if (typeof n === 'number' && Number.isFinite(n)) values[key] = Math.max(0, Math.min(100, n))
  }
  for (const key of ['duck', 'join', 'leave', 'chat', 'mention'] as const) {
    const flag = source?.[key]
    if (typeof flag === 'boolean') values[key] = flag
  }
  return values
}

// Explicit allowlist for both reads and writes. Session data lives in separate stores.
function clean(data?: Partial<Preferences>): Preferences {
  const lang = data?.language
  return {
    language: lang === 'ru' || lang === 'en' ? lang : navigator.language.startsWith('ru') ? 'ru' : 'en',
    autoTheater: data?.autoTheater === true,
    keys: cleanKeys(data?.keys),
    font: typeof data?.font === 'number' && data.font >= 12 && data.font <= 26 ? data.font : 14,
    rememberedName: typeof data?.rememberedName === 'string' ? data.rememberedName.slice(0, 100) : '',
    stream: profile(true, data?.stream),
    cinema: profile(false, data?.cinema),
  }
}

export function readPreferences() {
  try {
    const raw = localStorage.getItem(preferencesKey)
    if (raw) return clean(JSON.parse(raw))
    const defaults = clean()
    const old = localStorage.getItem('corvoicer-volume')
    if (old && Number.isFinite(+old) && +old >= 0 && +old <= 1) defaults.stream.stream = Math.round(+old * 100)
    return defaults
  } catch {
    return clean()
  }
}

export const usePreferences = create<Preferences>(() => readPreferences())

export function savePreferences(changes: Partial<Preferences>, reset = false) {
  const next = clean(reset ? {} : { ...usePreferences.getState(), ...changes })
  usePreferences.setState(next)
  try {
    if (reset) localStorage.removeItem(preferencesKey)
    else localStorage.setItem(preferencesKey, JSON.stringify(next))
    localStorage.removeItem('corvoicer-volume')
    return true
  } catch {
    return false
  }
}

export function useText() {
  const language = usePreferences((s) => s.language)
  return (en: string, ru: string) => (language === 'ru' ? ru : en)
}
