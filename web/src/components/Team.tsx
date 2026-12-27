import { useMemo } from 'react'

import { useParticipantStore, type Participant } from '../stores/participantStore'
import { useText } from '../stores/preferences'
import { messageKey, useChatStore } from '../stores/chatStore'
import { visibleText } from '../utils/chatText'

export function distinguish(people: Map<string, Participant>) {
  const result = new Map<string, Participant>()
  const names = new Map<string, string[]>()
  for (const p of people.values()) {
    const key = p.displayName.trim().toLowerCase()
    names.set(key, [...(names.get(key) ?? []), p.identity])
  }
  for (const p of people.values()) {
    const group = names.get(p.displayName.trim().toLowerCase())!
    // Sorting is local. Never expose a session ID as a disambiguator.
    result.set(
      p.identity,
      group.length === 1 ? p : { ...p, displayName: p.displayName + ' · ' + (group.sort().indexOf(p.identity) + 1) }
    )
  }
  return result
}
export function usePeople() {
  const map = useParticipantStore((s) => s.participants)
  return useMemo(() => distinguish(map), [map])
}

export function Avatar({ person: p, compact = false }: { person: Participant; compact?: boolean }) {
  const initials = p.displayName
    .replace(/ · \d+$/, '')
    .split(/\s+/)
    .slice(0, 2)
    .map((s) => Array.from(s)[0])
    .join('')
    .toUpperCase()
  return (
    <span
      aria-hidden
      className={
        'grid place-items-center shrink-0 rounded-full bg-mocha-surface1 font-semibold ' +
        (compact ? 'w-8 h-8 text-sm ' : 'w-10 h-10 text-base ') +
        (p.isSpeaking ? 'ring-2 ring-mocha-teal text-mocha-teal' : 'text-mocha-text')
      }
    >
      {initials}
    </span>
  )
}
export function MicState({ person: p }: { person: Participant }) {
  const t = useText()
  return (
    <span className={p.isSpeaking ? 'text-mocha-teal' : 'text-mocha-subtext1'}>
      {p.isMutedByOwner
        ? t('Muted by host', 'Запрет владельца')
        : p.isSpeaking
          ? t('Speaking', 'Говорит')
          : p.microphone
            ? t('Mic on', 'Микрофон включён')
            : t('Mic off', 'Микрофон выключен')}
    </span>
  )
}

export function Team({ playing, phrases }: { playing: boolean; phrases: (node: HTMLDivElement | null) => void }) {
  const t = useText()
  const people = usePeople()
  const recent = useChatStore((s) => s.recent)
  return (
    <section
      tabIndex={0}
      aria-label={t('Team voice', 'Разговор команды')}
      className="lobby h-full overflow-y-auto grid place-items-center p-4"
    >
      <div className="w-full max-w-3xl min-w-0 space-y-4">
        <h2 className="text-xl font-semibold">
          {t('Team voice', 'Разговор команды')} <span className="text-mocha-teal">· {people.size}</span>
        </h2>
        {playing && (
          <>
            <p className="hint">
              {t(
                'Broadcast reception is off. Quick replies request speech when possible.',
                'Приём эфира отключён. Быстрые ответы запрашивают озвучку, когда она доступна.'
              )}
            </p>
            <div ref={phrases} className="flex flex-wrap gap-2" />
            <div className="space-y-1">
              {recent.map(({ msg }) => (
                <p key={messageKey(msg)} className="truncate">
                  <strong className="text-mocha-teal">
                    {people.get(msg.author_id)?.displayName ?? msg.display_name}
                  </strong>{' '}
                  · {visibleText(msg.text).trim() || t('Spoiler', 'Спойлер')}
                </p>
              ))}
            </div>
          </>
        )}
        <ul className="grid gap-3 grid-cols-[repeat(auto-fit,minmax(min(100%,13rem),1fr))]">
          {Array.from(people.values()).map((p) => (
            <li key={p.identity} className="bg-mocha-surface0/90 flex items-center gap-3 rounded-2xl p-4 min-w-0">
              <Avatar person={p} />
              <div className="min-w-0">
                <p className="break-words font-medium">
                  {p.displayName}
                  {p.isLocal && t(' (You)', ' (Вы)')}
                </p>
                <p className="text-sm">
                  <MicState person={p} />
                </p>
              </div>
            </li>
          ))}
        </ul>
      </div>
    </section>
  )
}
