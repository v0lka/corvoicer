import { beforeEach, describe, expect, it } from 'vitest'

import { ducking, initListening, setPerson, useListening, voiceGain } from './listening'
import { preferencesKey, readPreferences, savePreferences, usePreferences } from './preferences'
import { inviteCode } from '../utils/inviteLink'

beforeEach(() => {
  savePreferences({}, true)
  initListening()
})

describe('device preferences', () => {
  it('only persists approved fields, keeps separate audio profiles and resets both', () => {
    const { stream } = usePreferences.getState()
    const untrusted = { ...stream, voices: 35, participantId: crypto.randomUUID(), text: 'private' }
    savePreferences({ autoTheater: true, language: 'ru', font: 20, stream: untrusted })
    setPerson(crypto.randomUUID(), { muted: true })
    const saved = readPreferences()
    expect(saved).toMatchObject({ language: 'ru', font: 20, stream: { voices: 35 }, cinema: { voices: 100 } })
    expect(Object.keys(saved).sort()).toEqual([
      'autoTheater',
      'cinema',
      'font',
      'keys',
      'language',
      'rememberedName',
      'stream',
    ])
    expect(JSON.parse(localStorage.getItem(preferencesKey)!)).toEqual(saved)
    expect(saved.stream).not.toHaveProperty('text')
    expect(saved.stream).not.toHaveProperty('participantId')
    savePreferences({}, true)
    expect(localStorage.getItem(preferencesKey)).toBeNull()
    expect(readPreferences().autoTheater).toBe(false)
    expect(readPreferences().stream.voices).toBe(100)
  })

  it('clamps invalid settings and falls back on broken storage', () => {
    localStorage.setItem(preferencesKey, JSON.stringify({ stream: { voices: 155, alerts: -1 }, font: -5 }))
    expect(readPreferences()).toMatchObject({ stream: { voices: 100, alerts: 0 }, font: 14 })
    localStorage.setItem(preferencesKey, '{')
    expect(readPreferences().cinema).toMatchObject({ duck: false, join: false, leave: false, chat: false })
  })

  it('accepts raw, query and fragment invitations on the service origin only', () => {
    const code = crypto.randomUUID()
    expect(inviteCode(' ' + code + ' ')).toBe(code)
    expect(inviteCode(location.origin + '/?token=' + code)).toBe(code)
    expect(inviteCode(location.origin + '/#token=' + code)).toBe(code)
    expect(inviteCode('https://example.net/?token=' + code)).toBe('')
    expect(inviteCode('javascript:alert(1)')).toBe('')
  })
})

describe('room listening', () => {
  it('keeps cinema quiet, the host muted and local restrictions scoped to a single visit', () => {
    initListening({ mode: 'cinema' }, true, true)
    expect(useListening.getState()).toMatchObject({ playing: false, streamMuted: true })
    setPerson('a', { muted: true })
    expect(voiceGain('a')).toBe(0)
    initListening({ mode: 'stream' })
    expect(useListening.getState()).toMatchObject({ playing: false, streamMuted: false })
    expect(voiceGain('a')).toBe(1)
  })
  it('applies one duck for audible remote speech only', () => {
    const levels = { ...usePreferences.getState().stream, voices: 50 }
    const people = new Map(
      ['self', 'a', 'b', 'blocked'].map((identity) => [
        identity,
        {
          identity,
          displayName: identity,
          isSpeaking: true,
          isLocal: identity === 'self',
          isMutedByOwner: identity === 'blocked',
        },
      ])
    )
    const reduced = () => ducking(useListening.getState(), levels, people)
    expect(reduced()).toBe(true)
    setPerson('a', { volume: 30 })
    expect(voiceGain('a', useListening.getState(), levels)).toBe(0.15)
    setPerson('b', { muted: true })
    expect(reduced()).toBe(true)
    useListening.setState({ deaf: true })
    expect(voiceGain('a')).toBe(0)
    expect(reduced()).toBe(false)
    useListening.setState({ deaf: false, playing: true })
    expect(reduced()).toBe(false)
    useListening.setState({ playing: false })
    setPerson('a', { volume: 0 })
    expect(reduced()).toBe(false)
  })
})

it('carries forward an older broadcast volume for Stream only until reset', () => {
  localStorage.setItem('corvoicer-volume', '0.25')
  expect(readPreferences()).toMatchObject({ stream: { stream: 25 }, cinema: { stream: 100 } })
  savePreferences({}, true)
  expect(readPreferences().stream.stream).toBe(100)
})
