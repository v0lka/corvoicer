import { useRef, useState, createContext, useContext } from 'react'

import { IconButton } from './IconButton'
import { useListening, useProfile, defaultPerson, setPerson } from '../stores/listening'
import { savePreferences, useText, type Profile } from '../stores/preferences'
import { playMentionSound, playChatSound, playJoinSound, playLeaveSound } from '../utils/sounds'
import { usePeople } from './Team'
import { Dialog } from './Common'

const LastLevels = createContext<Map<string, number> | null>(null)

function Level({
  id,
  label,
  value,
  change,
}: {
  id: string
  label: string
  value: number
  change: (n: number) => void
}) {
  const last = useContext(LastLevels)!
  const update = (next: number) => {
    if (value) last.set(id, value)
    change(next)
  }
  const t = useText()
  return (
    <div className="flex items-center gap-3">
      <label className="flex-1 min-w-0 break-words">
        {label} · {value}%
        <input
          className="block w-full mt-1"
          aria-label={label}
          type="range"
          min="0"
          max="100"
          value={value}
          onChange={(e) => update(+e.target.value)}
        />
      </label>
      <button
        className="btn"
        aria-label={label + ' · ' + (value ? t('Mute', 'Выключить') : t('Restore', 'Вернуть'))}
        onClick={() => update(value ? 0 : (last.get(id) ?? 100))}
      >
        {value ? t('Mute', 'Выключить') : t('Restore', 'Вернуть')}
      </button>
    </div>
  )
}

export function Mixer() {
  const last = useRef(new Map<string, number>())
  const [open, setOpen] = useState(false)
  const t = useText()
  const levels = useProfile()
  const { mode, people, streamMuted } = useListening()
  const participants = usePeople()
  const update = (patch: Partial<Profile>) => savePreferences({ [mode]: { ...levels, ...patch } })
  const title = t('Mixer', 'Микшер')
  return (
    <>
      <IconButton icon="mixer" label={title} aria-haspopup="dialog" onClick={() => setOpen(true)} />
      {open && (
        <LastLevels.Provider value={last.current}>
          <Dialog title={title} close={() => setOpen(false)}>
            <p className="hint">
              {mode === 'stream' ? t('Stream profile', 'Настройки стрима') : t('Cinema profile', 'Настройки кино')}
            </p>
            <Level
              id="Broadcast"
              label={t('Broadcast', 'Эфир')}
              value={levels.stream}
              change={(stream) => update({ stream })}
            />
            {streamMuted && (
              <button className="btn" onClick={() => useListening.setState({ streamMuted: false })}>
                {t('Unmute broadcast', 'Включить звук эфира')}
              </button>
            )}
            <Level
              id="Voices"
              label={t('Voices', 'Голоса')}
              value={levels.voices}
              change={(voices) => update({ voices })}
            />
            <Level
              id="Speech"
              label={t('Speech', 'Озвучка')}
              value={levels.speech}
              change={(speech) => update({ speech })}
            />
            <Level
              id="Alerts"
              label={t('Alerts', 'Уведомления')}
              value={levels.alerts}
              change={(alerts) => update({ alerts })}
            />
            <label className="block">
              <input type="checkbox" checked={levels.duck} onChange={(e) => update({ duck: e.target.checked })} />{' '}
              {t('Lower broadcast during speech', 'Приглушать эфир во время речи')}
            </label>
            {levels.duck && (
              <label className="block">
                {t('Reduce by', 'Уменьшить на')} {levels.depth}%
                <input
                  type="range"
                  className="block w-full"
                  value={levels.depth}
                  onChange={(e) => update({ depth: +e.target.value })}
                />
              </label>
            )}
            <fieldset className="space-y-2 border-t border-mocha-surface1 pt-3">
              <legend className="pr-3">{t('Sounds', 'Сигналы')}</legend>
              {(
                [
                  ['join', t('Join', 'Вход'), playJoinSound],
                  ['leave', t('Leave', 'Выход'), playLeaveSound],
                  ['mention', t('Mentions', 'Упоминания'), playMentionSound],
                  ['chat', t('Chat when watching', 'Чат при просмотре'), playChatSound],
                ] as const
              ).map(([key, label, play]) => (
                <div key={key} className="flex justify-between gap-2 items-center">
                  <label>
                    <input
                      type="checkbox"
                      checked={levels[key]}
                      onChange={(e) => update({ [key]: e.target.checked })}
                    />{' '}
                    {label}
                  </label>
                  <button
                    className="btn"
                    disabled={!levels.alerts}
                    aria-label={t('Preview ', 'Прослушать · ') + label}
                    onClick={() => play(true)}
                  >
                    {t('Preview', 'Прослушать')}
                  </button>
                </div>
              ))}
            </fieldset>
            {Array.from(participants.values())
              .filter((p) => !p.isLocal)
              .map((p) => {
                const person = people.get(p.identity) ?? defaultPerson
                return (
                  <div className="space-y-2 border-t border-mocha-surface1 pt-3" key={p.identity}>
                    <Level
                      id={p.identity}
                      label={p.displayName}
                      value={person.volume}
                      change={(volume) => setPerson(p.identity, { volume })}
                    />
                    <label>
                      <input
                        type="checkbox"
                        checked={person.muted}
                        aria-label={t('Mute locally · ', 'Не слышать у себя · ') + p.displayName}
                        onChange={(e) => setPerson(p.identity, { muted: e.target.checked })}
                      />{' '}
                      {t('Mute locally', 'Не слышать у себя')}
                    </label>
                  </div>
                )
              })}
          </Dialog>
        </LastLevels.Provider>
      )}
    </>
  )
}
