import { useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'

import { IconButton } from './IconButton'
import { visibleText } from '../utils/chatText'
import { EmojiPalette } from './EmojiPalette'
import { usePreferences, useText } from '../stores/preferences'
import { useListening } from '../stores/listening'
import { useSpeech } from '../services/speech'
import { chatLimit, speechLimit, lengthOf, speakable } from '../utils/chatText'
import { Dialog } from './Common'

import { usePeople } from './Team'
import { useChatStore } from '../stores/chatStore'
import type { References } from '../hooks/useChatActions'

interface Props {
  onSearch?: () => void
  onTyping?: (active: boolean) => void
  onSend: (text: string, requested?: boolean, refs?: References) => void
  disabled: boolean
  phraseTarget?: HTMLElement | null
}

export function Composer({ onSend, disabled, phraseTarget, onTyping, onSearch }: Props) {
  const t = useText()
  const { font } = usePreferences()
  const speechLanguage = useSpeech((s) => s.language)
  const muted = useListening((s) => s.ownerMuted)
  const [input, setInput] = useState('')
  const people = usePeople()
  const reply = useChatStore((s) => s.reply)
  const [mention, setMention] = useState('')
  const [selecting, setSelecting] = useState(false)
  const others = Array.from(people.values()).filter((p) => !p.isLocal)
  const [always, setAlways] = useState(false)
  const [panel, setPanel] = useState<'emoji' | 'phrases' | 'help' | null>(null)
  const [custom, setCustom] = useState<Record<number, string>>({})
  const phrases = [t('Yes', 'Да'), t('No', 'Нет'), t('Need help', 'Нужна помощь'), t('Away', 'Отхожу')]
  const field = useRef<HTMLTextAreaElement>(null)
  const composing = useRef(false)
  const count = lengthOf(input)
  const canSend = !disabled && !!input.trim() && count <= chatLimit
  const canSpeak = !muted && speakable(input)
  const primary = always && !muted
  useLayoutEffect(() => {
    const el = field.current!
    const resize = () => {
      el.style.height = 'auto'
      el.style.height = el.scrollHeight + 'px'
    }
    resize()
    if (typeof ResizeObserver === 'undefined') return
    let width = el.clientWidth
    const observer = new ResizeObserver(() => {
      if (width === el.clientWidth) return
      width = el.clientWidth
      resize()
    })
    observer.observe(el)
    return () => observer.disconnect()
  }, [input, font])
  useLayoutEffect(() => {
    if (reply?.message_id) field.current?.focus()
  }, [reply?.message_id])
  // Shared by the composer and the quick phrases so both send the pending
  // reply/mention references, stop the typing indicator and clear the
  // reply/mention state the same way.
  function submit(text: string, marked: boolean) {
    const trimmed = text.trim()
    if (disabled || !trimmed || lengthOf(text) > chatLimit || (marked && (muted || !speakable(text)))) return false
    if (reply || mention)
      onSend(trimmed, marked, {
        reply_to: reply?.message_id,
        quote: reply ? visibleText(reply.text) : undefined,
        mention_id: mention || undefined,
      })
    else onSend(trimmed, marked)
    onTyping?.(false)
    useChatStore.setState({ reply: null })
    setMention('')
    setSelecting(false)
    return true
  }
  function send(marked: boolean) {
    if (!canSend || (marked && !canSpeak)) return
    if (!submit(input, marked)) return
    setInput('')
    field.current?.focus()
  }
  function insert(native: string) {
    const el = field.current!
    const pos = el.selectionStart + native.length
    setInput(input.slice(0, el.selectionStart) + native + input.slice(el.selectionEnd))
    setPanel(null)
    requestAnimationFrame(() => {
      el.focus()
      el.setSelectionRange(pos, pos)
    })
  }
  const hint = primary
    ? t('Enter speaks · Ctrl/⌘ + Enter sends text', 'Enter с озвучкой · Ctrl/⌘ + Enter текст')
    : t('Enter sends text · Ctrl/⌘ + Enter speaks', 'Enter текст · Ctrl/⌘ + Enter с озвучкой')
  const help = t('Chat shortcuts and formatting', 'Клавиши и форматирование')
  const sendHint = muted
    ? t('Owner muted speech · Enter sends text', 'Владелец отключил озвучку · Enter текст')
    : hint
  const formatHint = t(
    'Shift + Enter for a new line · ||spoiler||',
    'Shift + Enter новая строка · ||спойлер||'
  )
  return (
    <div className="composer shrink-0 p-3 border-t border-mocha-surface0 space-y-2 text-xs text-mocha-subtext1">
      {phraseTarget &&
        createPortal(
          phrases.map((phrase, i) => {
            const value = (custom[i] ?? phrase).trim()
            return (
              <button
                key={i}
                className="btn max-w-full truncate"
                disabled={disabled || !value || lengthOf(value) > chatLimit}
                onClick={() => submit(value, !muted && speakable(value))}
              >
                {visibleText(value).trim() || t('Phrase', 'Фраза') + ' ' + (i + 1)}
              </button>
            )
          }),
          phraseTarget
        )}
      {reply && (
        <div className="flex items-center gap-1 text-mocha-teal">
          <span className="truncate">
            {t('Reply', 'Ответ')} ·{' '}
            {reply.deleted
              ? t('Message deleted', 'Сообщение удалено')
              : visibleText(reply.text).trim() || t('Spoiler', 'Спойлер')}
          </span>
          <IconButton
            icon="close"
            label={t('Cancel reply', 'Отменить ответ')}
            onClick={() => useChatStore.setState({ reply: null })}
          />
        </div>
      )}
      {mention && (
        <div className="flex items-center gap-1 text-mocha-yellow">
          <span className="truncate">@{people.get(mention)?.displayName ?? t('Guest', 'Гость')}</span>
          <IconButton
            icon="close"
            label={t('Remove mention', 'Убрать упоминание')}
            onClick={() => setMention('')}
          />
        </div>
      )}
      {selecting && (
        <div className="max-h-24 overflow-auto">
          {!others.length && t('No one else here', 'Других участников пока нет')}
          {others.map((p) => (
            <button
              key={p.identity}
              className="block btn max-w-full truncate"
              onClick={() => {
                setMention(p.identity)
                setSelecting(false)
                setInput(input.replace(/@$/u, ''))
                field.current?.focus()
              }}
            >
              @{p.displayName}
            </button>
          ))}
        </div>
      )}
      <div className="flex items-center gap-1.5 flex-wrap">
        <div
          className="tool-group"
          role="group"
          aria-label={t('Insert into message', 'Вставить в сообщение')}
        >
          <IconButton
            icon="mention"
            label={t('Mention', 'Упомянуть')}
            aria-expanded={selecting}
            onClick={() => setSelecting(!selecting)}
          />
          <IconButton
            icon="emoji"
            label={t('Emoji', 'Эмодзи')}
            aria-haspopup="dialog"
            onClick={() => setPanel('emoji')}
          />
          <IconButton
            icon="phrases"
            label={t('Phrases', 'Фразы')}
            aria-haspopup="dialog"
            onClick={() => setPanel('phrases')}
          />
        </div>
        <div className="tool-group" role="group" aria-label={t('Search and help', 'Поиск и справка')}>
          {onSearch && (
            <IconButton
              icon="search"
              label={t('Search room history', 'Поиск по истории комнаты')}
              aria-haspopup="dialog"
              onClick={onSearch}
              disabled={disabled}
            />
          )}
          <IconButton icon="help" label={help} aria-haspopup="dialog" onClick={() => setPanel('help')} />
        </div>
        <span className="ml-auto tabular-nums">
          {count} / {chatLimit}
        </span>
      </div>
      <textarea
        data-chat-input
        ref={field}
        rows={1}
        value={input}
        aria-label={t('Message', 'Сообщение')}
        aria-describedby="chat-hint"
        placeholder={
          disabled
            ? t('Offline · draft only', 'Нет связи · черновик')
            : t('Type a message…', 'Написать сообщение…')
        }
        onCompositionStart={() => {
          composing.current = true
        }}
        onCompositionEnd={() => {
          composing.current = false
        }}
        onChange={(e) => {
          const value = e.target.value
          setInput(value)
          setSelecting(/(?:^|\s)@$/u.test(value))
          onTyping?.(!!value)
        }}
        onKeyDown={(e) => {
          if (
            e.key !== 'Enter' ||
            e.shiftKey ||
            e.altKey ||
            e.nativeEvent.isComposing ||
            e.keyCode === 229 ||
            composing.current
          )
            return
          e.preventDefault()
          if (!e.repeat) send((e.ctrlKey || e.metaKey) !== primary)
        }}
        style={{ fontSize: font, maxHeight: 'calc(5lh + 0.75rem)' }}
        className="block w-full resize-none overflow-y-auto rounded-lg bg-mocha-surface0 px-2 py-1.5 leading-normal text-mocha-text placeholder-mocha-subtext0"
      />
      <div className="tool-group send-options" role="group" aria-label={t('Send options', 'Отправка')}>
        <button
          className={!primary && canSend ? 'primary' : 'btn'}
          disabled={!canSend}
          onClick={() => send(false)}
        >
          {t('Send', 'Отправить')}
          {!primary && <span aria-hidden="true"> ↵</span>}
        </button>
        <button
          className={primary && canSend && canSpeak ? 'primary' : 'btn'}
          aria-label={t('Send with speech', 'Отправить с озвучкой')}
          disabled={!canSend || !canSpeak}
          onClick={() => send(true)}
        >
          {t('With speech', 'С озвучкой')}
          {primary && <span aria-hidden="true"> ↵</span>}
        </button>
      </div>
      <label className="flex gap-2 items-center">
        <input
          type="checkbox"
          checked={primary}
          disabled={muted}
          onChange={(e) => setAlways(e.target.checked)}
        />
        {t('Speak my messages', 'Озвучивать мои реплики')} · {speechLanguage.toUpperCase()} · {speechLimit}
      </label>
      <div id="chat-hint" className="text-mocha-subtext0">
        <p className={muted || primary ? '' : 'sr-only'}>{sendHint}</p>
        <p className="sr-only">{formatHint}</p>
        <p role="status" className="text-mocha-yellow">
          {count > chatLimit
            ? t('Shorten the message.', 'Сократите сообщение.')
            : input.trim() && !muted && !canSpeak
              ? t(
                  'Use up to 160 characters of readable text or send without speech.',
                  'Для озвучки нужен открытый текст до 160 символов. Можно отправить без озвучки.'
                )
              : null}
        </p>
      </div>
      {panel === 'help' && (
        <Dialog title={help} close={() => setPanel(null)}>
          <p>{sendHint}</p>
          <p>{t('Shift + Enter starts a new line.', 'Shift + Enter добавляет новую строку.')}</p>
          <p>
            {t(
              'Hide a spoiler with double bars on both sides.',
              'Выделите спойлер двойными чертами с обеих сторон.'
            )}
            <code className="block mt-2 text-mocha-mauve">{t('||spoiler||', '||спойлер||')}</code>
          </p>
        </Dialog>
      )}
      {panel === 'emoji' && (
        <Dialog title={t('Emoji', 'Эмодзи')} close={() => setPanel(null)}>
          <EmojiPalette insert={insert} />
        </Dialog>
      )}
      {panel === 'phrases' && (
        <Dialog title={t('Quick phrases', 'Быстрые фразы')} close={() => setPanel(null)}>
          <p className="hint">
            {t(
              'Edits last until you leave. Speech requests need readable text up to 160 characters.',
              'Правки действуют до выхода. Для озвучки нужен открытый текст до 160 символов.'
            )}
          </p>
          {phrases.map((phrase, i) => {
            const text = custom[i] ?? phrase
            const marked = !muted && speakable(text)
            return (
              <div key={i} className="flex flex-wrap gap-2">
                <input
                  className="field flex-1 min-w-32"
                  value={text}
                  aria-label={t('Phrase ', 'Фраза ') + (i + 1)}
                  onChange={(e) => setCustom({ ...custom, [i]: e.target.value })}
                />
                <button
                  className="btn"
                  disabled={disabled || !text.trim() || lengthOf(text) > chatLimit}
                  onClick={() => {
                    submit(text, marked)
                    setPanel(null)
                  }}
                >
                  {marked ? t('With speech', 'С озвучкой') : t('Send text', 'Текстом')}
                </button>
              </div>
            )
          })}
        </Dialog>
      )}
    </div>
  )
}
