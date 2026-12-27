import { useEffect, useRef, useState } from 'react'

import type { ChatAction, ChatControls } from '../hooks/useChatSync'
import { currentMessage, useChatStore, type ChatEntry } from '../stores/chatStore'
import { useRoomStore } from '../stores/roomStore'
import { useText } from '../stores/preferences'
import type { ChatMessage } from '../types'
import { chatLimit, lengthOf, visibleText } from '../utils/chatText'
import { Dialog } from './Common'
import { IconButton } from './IconButton'
import { ChatRow } from './ChatRow'
import { usePeople } from './Team'

type View = 'search' | 'context' | 'actions' | 'edit' | 'delete'
export function useChatTools(controls?: ChatControls) {
  const [view, setView] = useState<View | null>(null)
  const [selected, setSelected] = useState<ChatEntry | null>(null)
  const [draft, setDraft] = useState('')
  const [query, setQuery] = useState('')
  const [searched, setSearched] = useState('')
  const [results, setResults] = useState<ChatMessage[]>([])
  const [more, setMore] = useState(false)
  const [target, setTarget] = useState('')
  const [failed, setFailed] = useState(false)
  const [busy, setBusy] = useState(false)
  const request = useRef(0)
  const close = () => {
    request.current++
    setView(null)
    setBusy(false)
    setFailed(false)
    setResults([])
    setSelected(null)
    setDraft('')
  }
  const run = async (cmd: ChatAction) => {
    if (!controls) return
    const token = ++request.current
    setBusy(true)
    setFailed(false)
    try {
      const page = await controls.command(cmd)
      if (token !== request.current) return
      if (cmd.action === 'search' || cmd.action === 'context') {
        setResults((prev) => (cmd.before ? [...prev, ...page.messages] : page.messages))
        setMore(!!page.more)
      } else if (view !== 'context' || cmd.action !== 'react') close()
    } catch {
      if (token === request.current) setFailed(true)
    } finally {
      if (token === request.current) setBusy(false)
    }
  }
  const context = (message_id: string) => {
    close()
    setTarget(message_id)
    setView('context')
    void run({ action: 'context', message_id })
  }
  const actions = (row: ChatEntry) => {
    close()
    setSelected(row)
    setView('actions')
  }
  const react = (row: ChatEntry, emoji: string) =>
    void run({
      action: 'react',
      message_id: row.message_id,
      emoji,
      enabled: !row.reactions?.some((r) => r.emoji === emoji && r.mine),
    })
  return {
    view,
    setView,
    selected,
    draft,
    setDraft,
    query,
    setQuery,
    searched,
    setSearched,
    openSearch: () => {
      close()
      setQuery('')
      setSearched('')
      setView('search')
    },
    results,
    more,
    target,
    busy,
    failed,
    run,
    context,
    actions,
    react,
    close,
  }
}
export type Tools = ReturnType<typeof useChatTools>

export function ChatTools({ tools, disabled }: { tools: Tools; disabled: boolean }) {
  const {
    view,
    setView,
    selected,
    draft,
    setDraft,
    query,
    setQuery,
    searched,
    setSearched,
    results,
    more,
    target,
    busy,
    failed,
    run,
    context,
    react,
    close,
  } = tools
  const t = useText()
  const people = usePeople()
  const changes = useChatStore((s) => s.changes)
  const pin = useChatStore((s) => s.pin)
  const [folded, setFolded] = useState(false)
  const owner = useRoomStore((s) => s.role === 'owner')
  const row = selected && currentMessage(selected, changes)
  const mine = row && people.get(row.author_id)?.isLocal
  const titles = {
    actions: t('Message actions', 'Действия с сообщением'),
    search: t('Search room history', 'Поиск по истории комнаты'),
    context: t('Message context', 'Контекст сообщения'),
    edit: t('Edit message', 'Изменить сообщение'),
    delete: t('Delete message?', 'Удалить сообщение?'),
  }
  const removed = t('Message deleted', 'Сообщение удалено')
  const unavailable = busy || disabled
  const match = useRef<HTMLDivElement>(null)
  const hits = results
    .map((m) => currentMessage(m, changes))
    .filter(
      (m) =>
        view !== 'search' ||
        (!m.deleted && visibleText(m.text).toLowerCase().includes(searched.toLowerCase()))
    )
  useEffect(() => {
    if (view === 'context' && results.length) {
      match.current?.focus({ preventScroll: true })
      match.current?.scrollIntoView?.({ block: 'center' })
    }
  }, [results, view])
  const error = failed && (
    <p role="alert" className="text-mocha-yellow">
      {t('Could not complete the action. Try again.', 'Не удалось выполнить действие. Повторите попытку.')}
    </p>
  )
  return (
    <>
      <div className="px-3 py-1 text-xs space-y-1 empty:hidden">
        {pin && (
          <div className="flex items-center gap-1 rounded-xl bg-mocha-surface0/60 pr-2">
            <IconButton
              icon="pin"
              label={
                folded
                  ? t('Show pinned message', 'Показать закреп')
                  : t('Collapse pinned message', 'Свернуть закреп')
              }
              aria-expanded={!folded}
              onClick={() => setFolded(!folded)}
              className="text-mocha-yellow"
            />
            {folded && <span>{t('Pinned', 'Закреп')}</span>}
            {!folded && (
              <button className="text-left truncate flex-1" onClick={() => context(pin.message_id)}>
                {visibleText(pin.text).trim() || t('Spoiler', 'Спойлер')}
              </button>
            )}
          </div>
        )}
        {!view && error}
      </div>
      {view && (
        <Dialog title={titles[view]} close={close}>
          {view === 'search' && (
            <form
              className="flex flex-wrap gap-2"
              onSubmit={(e) => {
                e.preventDefault()
                if (!query.trim() || unavailable) return
                setSearched(query.trim())
                void run({ action: 'search', text: query.trim() })
              }}
            >
              <input
                className="field flex-1 min-w-0"
                aria-label={titles.search}
                maxLength={chatLimit}
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
              <button className="primary" disabled={unavailable || !query.trim()}>
                {t('Search', 'Найти')}
              </button>
            </form>
          )}
          {busy && <p role="status">{t('Loading…', 'Загрузка…')}</p>}
          {error}
          {view === 'search' && (
            <>
              {searched && !hits.length && !busy && !failed && (
                <p role="status">{t('No results', 'Ничего не найдено')}</p>
              )}
              {hits.map((m) => (
                <button
                  key={m.message_id}
                  className="block text-left w-full rounded-lg bg-mocha-surface0 p-2 break-words"
                  onClick={() => context(m.message_id)}
                >
                  <span className="text-mocha-mauve">
                    {people.get(m.author_id)?.displayName ?? m.display_name} ·{' '}
                    {new Date(m.created_at).toLocaleString()}
                  </span>
                  <span className="block line-clamp-3">{snippet(visibleText(m.text), searched)}</span>
                </button>
              ))}
              {more && results.length > 0 && (
                <button
                  className="btn"
                  disabled={unavailable}
                  onClick={() =>
                    void run({ action: 'search', text: searched, before: results.at(-1)?.message_id })
                  }
                >
                  {t('More results', 'Ещё результаты')}
                </button>
              )}
            </>
          )}
          {view === 'context' && (
            <>
              {!hits.length && !busy && !failed && <p>{removed}</p>}
              {hits
                .slice()
                .reverse()
                .map((m) => (
                  <div
                    key={m.message_id}
                    ref={target === m.message_id ? match : null}
                    tabIndex={target === m.message_id ? -1 : undefined}
                    className={target === m.message_id ? 'rounded-lg ring-2 ring-mocha-teal p-2' : ''}
                  >
                    {target === m.message_id && (
                      <p className="text-mocha-mauve text-xs">
                        {t('Selected message', 'Выбранное сообщение')}
                      </p>
                    )}
                    <ChatRow
                      msg={m}
                      disabled={disabled}
                      invite={false}
                      recipient={m.mention_id ? people.get(m.mention_id)?.displayName : undefined}
                      author={people.get(m.author_id)?.displayName}
                      tools={tools}
                    />
                  </div>
                ))}
            </>
          )}
          {row &&
            (row.deleted ? (
              <p>{removed}</p>
            ) : (
              <>
                {view === 'actions' && (
                  <>
                    <p className="line-clamp-3 break-words">
                      {visibleText(row.text).trim() || t('Spoiler', 'Спойлер')}
                    </p>
                    <div className="flex flex-wrap gap-2">
                      {['👍', '❤️', '😂', '😮', '😢', '👏'].map((emoji) => (
                        <button
                          className="choice"
                          key={emoji}
                          aria-pressed={!!row.reactions?.some((r) => r.emoji === emoji && r.mine)}
                          disabled={unavailable}
                          onClick={() => react(row, emoji)}
                        >
                          {emoji}
                        </button>
                      ))}
                    </div>
                    <div className="flex flex-wrap gap-2">
                      <button
                        className="primary"
                        onClick={() => {
                          useChatStore.setState({ reply: row })
                          close()
                        }}
                      >
                        {t('Reply', 'Ответить')}
                      </button>
                      {owner && (
                        <button
                          className="btn"
                          disabled={unavailable}
                          onClick={() =>
                            void run({
                              action: 'pin',
                              message_id: pin?.message_id === row.message_id ? '' : row.message_id,
                            })
                          }
                        >
                          {pin?.message_id === row.message_id
                            ? t('Unpin', 'Открепить')
                            : pin
                              ? t('Replace pin', 'Заменить закреп')
                              : t('Pin', 'Закрепить')}
                        </button>
                      )}
                      {mine && (
                        <>
                          <button
                            className="btn"
                            onClick={() => {
                              setDraft(row.text)
                              setView('edit')
                            }}
                          >
                            {t('Edit', 'Изменить')}
                          </button>
                          <button className="btn text-mocha-maroon" onClick={() => setView('delete')}>
                            {t('Delete', 'Удалить')}
                          </button>
                        </>
                      )}
                    </div>
                  </>
                )}
                {view === 'edit' && (
                  <>
                    <textarea
                      className="field w-full"
                      rows={5}
                      aria-label={titles.edit}
                      value={draft}
                      onChange={(e) => setDraft(e.target.value)}
                    />
                    <button
                      className="primary"
                      disabled={unavailable || !draft.trim() || lengthOf(draft.trim()) > chatLimit}
                      onClick={() =>
                        void run({ action: 'edit', message_id: row.message_id, text: draft.trim() })
                      }
                    >
                      {t('Save changes', 'Сохранить изменения')}
                    </button>
                  </>
                )}
                {view === 'delete' && (
                  <>
                    <p>
                      {t(
                        'This removes the text for everyone. It cannot undo speech already heard.',
                        'Текст исчезнет у всех. Уже прозвучавшую реплику отозвать нельзя.'
                      )}
                    </p>
                    <button
                      className="btn text-mocha-maroon"
                      disabled={unavailable}
                      onClick={() => void run({ action: 'delete', message_id: row.message_id })}
                    >
                      {t('Delete for everyone', 'Удалить у всех')}
                    </button>
                  </>
                )}
              </>
            ))}
        </Dialog>
      )}
    </>
  )
}

function snippet(text: string, query: string) {
  const start = Math.max(0, text.toLowerCase().indexOf(query.toLowerCase()) - 40)
  return (start ? '…' : '') + text.slice(start, start + 160) + (text.length > start + 160 ? '…' : '')
}
