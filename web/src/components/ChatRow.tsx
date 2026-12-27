import { useState } from 'react'
import type { ChatEntry } from '../stores/chatStore'
import { useText } from '../stores/preferences'
import { fragments, speakable } from '../utils/chatText'
import { requestSpeech, useSpeech } from '../services/speech'

import { useParticipantStore } from '../stores/participantStore'
import { IconButton } from './IconButton'
import type { Tools } from './ChatTools'

interface Props {
  tools?: Tools
  msg: ChatEntry
  recipient?: string
  author?: string
  invite: boolean
  disabled: boolean
  onRetry?: (msg: ChatEntry, which: 'delivery' | 'storage') => void
}
function Spoiler({ text }: { text: string }) {
  const t = useText()
  const [open, setOpen] = useState(false)
  return (
    <>
      <button className="underline text-mocha-yellow" aria-expanded={open} onClick={() => setOpen(!open)}>
        {open ? t('Hide spoiler', 'Скрыть спойлер') : t('Show spoiler', 'Показать спойлер')}
      </button>
      {open && ' ' + text}
    </>
  )
}
export function ChatRow({ tools, msg, author, recipient, invite, disabled, onRetry }: Props) {
  const t = useText()
  const name = author || msg.display_name || t('Guest', 'Гость')
  const mentioned = useParticipantStore((s) =>
    msg.mention_id ? s.participants.get(msg.mention_id)?.isLocal : false
  )
  const removed = t('Message deleted', 'Сообщение удалено')
  if (msg.deleted) return <div className="text-mocha-subtext0 italic text-sm">{removed}</div>
  const read = t('Read aloud', 'Прочитать вслух')
  const canRead = speakable(msg.text)
  const canManage = tools && !msg.not_persisted
  return (
    <div className={'break-words ' + (mentioned ? 'rounded-lg p-2 bg-mocha-surface2/40' : '')}>
      <div className="flex items-start gap-1">
        <div className="flex-1 min-w-0">
          {mentioned && <span className="text-xs text-mocha-yellow mr-1">{t('For you', 'Вам')} ·</span>}
          {msg.reply_to && (
            <button
              disabled={!tools}
              onClick={() => tools?.context(msg.reply_to!)}
              className="block truncate border-l-2 border-mocha-teal pl-2 max-w-full text-xs text-mocha-mauve"
            >
              ↪{' '}
              {msg.quote === undefined
                ? t('Original message', 'Исходное сообщение')
                : msg.quote === ''
                  ? removed
                  : msg.quote.trim() || t('Spoiler', 'Спойлер')}
            </button>
          )}
          <time className="text-mocha-subtext0 text-xs tabular-nums mr-2" dateTime={msg.created_at}>
            {new Date(msg.created_at).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })}
          </time>
          <span className="text-mocha-mauve text-xs font-medium">{name}</span>
          {recipient && !mentioned && <span className="ml-1 text-mocha-sky text-xs">@{recipient}</span>}
          <span className="text-mocha-text ml-1.5 whitespace-pre-wrap">
            {fragments(msg.text).map(({ kind, value }, i) =>
              kind === 'hidden' ? (
                <Spoiler key={i + value} text={value} />
              ) : kind === 'link' ? (
                <a
                  key={i}
                  className="underline text-mocha-blue"
                  href={value}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  {value}
                </a>
              ) : (
                value
              )
            )}
          </span>
          {msg.edited && <span className="text-xs text-mocha-subtext0 ml-1">{t('edited', 'изменено')}</span>}
        </div>
        {(canManage || canRead) && (
          <div
            className="message-actions"
            role="group"
            aria-label={t('Message from ', 'Сообщение от ') + name}
          >
            {canRead && (
              <IconButton
                icon={msg.requested ? 'volume' : 'read'}
                label={read + ' · ' + name}
                className={msg.requested ? 'text-mocha-teal' : 'text-mocha-overlay2'}
                onClick={() => requestSpeech(msg, true)}
              />
            )}
            {canManage && (
              <IconButton
                icon="more"
                className="text-mocha-overlay2"
                label={t('Message actions', 'Действия с сообщением') + ' · ' + name}
                aria-haspopup="dialog"
                onClick={() => tools.actions(msg)}
              />
            )}
          </div>
        )}
      </div>
      {!!msg.reactions?.length && (
        <div className="flex flex-wrap gap-1">
          {msg.reactions.map((r) => (
            <button
              key={r.emoji}
              className="choice text-xs"
              aria-pressed={r.mine}
              disabled={!tools || tools.busy || disabled}
              onClick={() => tools?.react(msg, r.emoji)}
            >
              {r.mine ? '✓ ' : ''}
              {r.emoji} {r.count}
            </button>
          ))}
        </div>
      )}
      {!msg.edited && msg.incoming && msg.requested && (
        <span className="sr-only">{t('Speech requested', 'Запрошена озвучка')}</span>
      )}
      {invite && (
        <button
          className="block text-mocha-mauve underline text-sm"
          onClick={() => useSpeech.setState({ consent: 'selected', people: new Set([msg.author_id]) })}
        >
          {t('Listen to ' + name + ' in this room', 'Слушать ' + name + ' в этой комнате')}
        </button>
      )}
      {!msg.edited && msg.delivery && (
        <div className="text-xs text-mocha-subtext0" role="status">
          {msg.delivery === 'pending' && t('Sending…', 'Отправка…')}
          {msg.delivery === 'done' &&
            msg.requested &&
            t('Sent with a speech request', 'Отправлено с запросом озвучки')}
          {msg.storage === 'pending' && t(' Saving…', ' Сохранение…')}
          {msg.delivery === 'failed' && (
            <button
              className="block underline text-mocha-yellow"
              disabled={disabled}
              onClick={() => onRetry?.(msg, 'delivery')}
            >
              {t('Live send failed · Retry sending', 'Ошибка доставки · Повторить отправку')}
            </button>
          )}
          {msg.storage === 'failed' && (
            <button
              className="block underline text-mocha-yellow"
              disabled={disabled}
              onClick={() => onRetry?.(msg, 'storage')}
            >
              {t('Not saved · Retry saving', 'Не сохранено · Повторить сохранение')}
            </button>
          )}
        </div>
      )}
    </div>
  )
}
