import { useState, useEffect } from 'react'

import { useSpeech, localVoices, selectedVoice, disableSpeech, skipSpeech, testSpeech } from '../services/speech'
import { usePeople } from './Team'
import { useListening, useProfile } from '../stores/listening'
import { useText, savePreferences } from '../stores/preferences'

function SpeechFailure() {
  const t = useText()
  const error = useSpeech((s) => s.error)
  if (!error) return null
  return (
    <p role="alert" className="text-sm text-mocha-yellow">
      {error === 'blocked'
        ? t('Speech blocked. Test it again.', 'Озвучка заблокирована. Повторите проверку.')
        : error === 'missing'
          ? t('Choose or install a local voice.', 'Выберите или установите локальный голос.')
          : t(
              'Check volume, participant status and local mutes.',
              'Проверьте громкость, присутствие и запреты речи.'
            )}
    </p>
  )
}

export function Speaking() {
  const t = useText()
  const { speaker, error } = useSpeech()
  if (!speaker && !error) return null
  return (
    <div className="flex flex-wrap gap-2 text-sm items-center rounded-xl px-3 py-1 bg-mocha-crust text-mocha-teal">
      {speaker && (
        <>
          <span className="break-all" role="status">
            {speaker} · {t('speech', 'озвучка')}
          </span>
          <button className="btn" onClick={skipSpeech}>
            {t('Skip', 'Пропустить')}
          </button>
        </>
      )}
      {error && (
        <>
          <SpeechFailure />
          <button className="btn" onClick={testSpeech}>
            {t('Test speech', 'Проверить озвучку')}
          </button>
        </>
      )}
      <button
        className="btn"
        onClick={() => {
          disableSpeech()
          useSpeech.setState({ error: null })
        }}
      >
        {t('Turn off speech', 'Выключить озвучку')}
      </button>
    </div>
  )
}

export function SpeechSettings() {
  const t = useText()
  const s = useSpeech()
  const levels = useProfile()
  const { mode, deaf } = useListening()
  const participants = usePeople()
  const [voices, setVoices] = useState(localVoices)
  useEffect(() => {
    const refresh = () => setVoices(localVoices())
    window.speechSynthesis?.addEventListener('voiceschanged', refresh)
    refresh()
    return () => window.speechSynthesis?.removeEventListener('voiceschanged', refresh)
  }, [])
  const languages = Array.from(new Set(['ru', 'en', ...voices.map((v) => v.lang.toLowerCase().split(/[-_]/)[0])]))
  return (
    <section className="space-y-3">
      <p className="hint">
        {t(
          'Local voices only · System output. Leaving the room or reloading resets this setting to “All marked messages”.',
          'Только локальные голоса · Системный выход. После выхода из комнаты или перезагрузки страницы снова включится режим «Все помеченные реплики».'
        )}
      </p>
      <label className="block">
        {t('Read marked messages', 'Читать помеченные сообщения')}
        <select
          className="field"
          value={s.consent}
          onChange={(e) => {
            if (e.target.value === 'off') disableSpeech()
            else useSpeech.setState({ consent: e.target.value === 'all' ? 'all' : 'selected' })
          }}
        >
          <option value="off">{t('Off', 'Выключено')}</option>
          <option value="selected">{t('Selected people only', 'Только выбранные люди')}</option>
          <option value="all">{t('All marked messages', 'Все помеченные реплики')}</option>
        </select>
      </label>
      {s.consent === 'selected' && (
        <fieldset className="space-y-1">
          <legend>{t('People in this room', 'Люди в комнате')}</legend>
          {Array.from(participants.values())
            .filter((p) => !p.isLocal)
            .map((p) => (
              <label className="block break-words" key={p.identity}>
                <input
                  type="checkbox"
                  checked={s.people.has(p.identity)}
                  onChange={(e) => {
                    const people = new Set(s.people)
                    if (e.target.checked) people.add(p.identity)
                    else people.delete(p.identity)
                    useSpeech.setState({ people })
                  }}
                />{' '}
                {p.displayName}
                {p.isMutedByOwner && t(' · muted by owner', ' · запрет владельца')}
              </label>
            ))}
        </fieldset>
      )}
      <label className="block">
        {t('Speech language', 'Язык озвучки')}
        <select
          className="field"
          value={s.language}
          onChange={(e) => useSpeech.setState({ language: e.target.value, voice: '', error: null })}
        >
          {languages.map((lang) => (
            <option key={lang} value={lang}>
              {lang === 'ru' ? 'Русский' : lang === 'en' ? 'English' : lang}
            </option>
          ))}
        </select>
      </label>
      <label className="block">
        {t('Local voice', 'Локальный голос')}
        <select
          className="field"
          value={s.voice}
          onChange={(e) => useSpeech.setState({ voice: e.target.value, error: null })}
        >
          <option value="">{t('First available', 'Первый доступный')}</option>
          {voices
            .filter((v) => v.lang.toLowerCase().split(/[-_]/)[0] === s.language)
            .map((v) => (
              <option key={v.voiceURI} value={v.voiceURI}>
                {v.name}
              </option>
            ))}
        </select>
      </label>
      {!selectedVoice() && (
        <p className="hint">
          {t(
            'No matching voice. Choose a language or install a system voice. Text remains available.',
            'Нет подходящего голоса. Выберите язык или установите голос в системе. Текст останется доступен.'
          )}
        </p>
      )}
      <label className="block">
        {t('Speaking rate', 'Темп')} · {s.rate}×
        <input
          className="block w-full"
          type="range"
          min="0.5"
          max="2"
          step="0.1"
          value={s.rate}
          onChange={(e) => useSpeech.setState({ rate: +e.target.value })}
        />
      </label>
      <label className="block">
        {t('Speech volume', 'Громкость озвучки')} · {levels.speech}%
        <input
          className="block w-full"
          type="range"
          value={levels.speech}
          onChange={(e) => savePreferences({ [mode]: { ...levels, speech: +e.target.value } })}
        />
      </label>
      <label className="block">
        <input type="checkbox" checked={s.names} onChange={(e) => useSpeech.setState({ names: e.target.checked })} />{' '}
        {t('Say the name first', 'Произносить имя')}
      </label>
      {deaf && <p className="hint">{t('Voices and speech are muted.', 'Разговор и озвучка отключены.')}</p>}
      <button className="btn" onClick={testSpeech}>
        {t('Test speech', 'Проверить озвучку')}
      </button>
      <SpeechFailure />
    </section>
  )
}
