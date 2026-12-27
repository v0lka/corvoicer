import { Fragment, useRef, useLayoutEffect, useCallback, type ComponentProps } from 'react'

import { usePeople } from './Team'
import { Composer } from './Composer'
import { ChatTools, useChatTools } from './ChatTools'
import type { ChatControls } from '../hooks/useChatSync'
import { ChatRow } from './ChatRow'
import { useSpeech } from '../services/speech'
import { useListening } from '../stores/listening'
import { usePreferences, useText } from '../stores/preferences'
import { useChatStore, messageKey, type ChatEntry } from '../stores/chatStore'

interface Props {
  controls?: ChatControls
  onSend: ComponentProps<typeof Composer>['onSend']
  onRetry?: (msg: ChatEntry, which: 'storage' | 'delivery') => void
  retryHistory?: () => void
  disabled: boolean
  loadingHistory?: boolean
  onLoadOlder?: () => void
  loadingOlder?: boolean
  announcement?: string
  visible?: boolean
  phraseTarget?: HTMLElement | null
}

// NEAR_TOP_PX — how close to the top edge the viewport must be to request the
// next older history page.
const NEAR_TOP_PX = 40
// NEAR_BOTTOM_PX — how close to the bottom edge counts as "following the chat".
const NEAR_BOTTOM_PX = 2

interface ScrollMetrics {
  scrollHeight: number
  scrollTop: number
  clientHeight: number
}

interface ListState {
  count: number
  firstId: string | null
}

function readMetrics(el: HTMLDivElement): ScrollMetrics {
  return { scrollHeight: el.scrollHeight, scrollTop: el.scrollTop, clientHeight: el.clientHeight }
}

export function ChatPanel({
  controls,
  onSend,
  onRetry,
  retryHistory,
  disabled,
  loadingHistory,
  onLoadOlder,
  loadingOlder,
  announcement,
  visible = true,
  phraseTarget,
}: Props) {
  const t = useText()
  const people = usePeople()
  const tools = useChatTools(controls)
  const typing = useChatStore((s) => s.typing).filter((id) => people.has(id))
  const unread = useChatStore((s) => s.unread)
  const { font, language } = usePreferences()
  const messages = useChatStore((s) => s.messages)
  const hasMoreHistory = useChatStore((s) => s.hasMoreHistory)
  const prompt = useSpeech((s) => s.consent === 'off')
  const stream = useListening((s) => s.mode === 'stream')
  const first = prompt && stream ? messages.find((m) => !m.deleted && !m.edited && m.incoming && m.requested) : null
  const persisted = useRef(false)
  const wasVisible = useRef(visible)
  const messagesContainerRef = useRef<HTMLDivElement>(null)
  const scrollRef = useRef<ScrollMetrics>({ scrollHeight: 0, scrollTop: 0, clientHeight: 0 })
  const listRef = useRef<ListState>({ count: 0, firstId: null })

  const acknowledge = useCallback(
    (el: HTMLDivElement) => {
      if (
        visible &&
        !document.hidden &&
        el.clientHeight > 0 &&
        el.scrollHeight - el.scrollTop - el.clientHeight <= NEAR_BOTTOM_PX
      )
        useChatStore.getState().markRead()
    },
    [visible]
  )
  useLayoutEffect(() => {
    const check = () => {
      if (messagesContainerRef.current) acknowledge(messagesContainerRef.current)
    }
    document.addEventListener('visibilitychange', check)
    return () => document.removeEventListener('visibilitychange', check)
  }, [acknowledge])
  // Keeps the viewport anchored when an older page is prepended, jumps to the
  // latest message on the first history page, and autoscrolls for new messages
  // only when the reader is already at (or near) the bottom edge.
  useLayoutEffect(() => {
    const el = messagesContainerRef.current
    if (!el) return
    if (!visible) {
      wasVisible.current = false
      return
    }
    const revealed = !wasVisible.current
    wasVisible.current = true

    const prevScroll = scrollRef.current
    const prevList = listRef.current
    const firstId = messages.length > 0 ? messageKey(messages[0]) : null
    const distanceFromBottom = prevScroll.scrollHeight - prevScroll.scrollTop - prevScroll.clientHeight
    // A prepend keeps every rendered message and only adds older ones in front;
    // if the previously first message vanished, the list was replaced instead.
    const prevFirstStillPresent =
      prevList.firstId !== null && messages.some((m) => messageKey(m) === prevList.firstId)

    if (revealed && el.scrollTop === 0 && prevScroll.scrollTop > 0) {
      // display:none resets the scroll offset while the panel is hidden. Restore
      // the reader's position, or follow the latest message if they were at the
      // bottom before the panel was hidden.
      el.scrollTop =
        distanceFromBottom <= NEAR_BOTTOM_PX ? el.scrollHeight : Math.min(prevScroll.scrollTop, el.scrollHeight)
    } else if (
      (prevList.count === 0 && messages.length > 0) ||
      (firstId !== prevList.firstId && !persisted.current && messages.some((m) => !m.not_persisted))
    ) {
      el.scrollTop = el.scrollHeight
    } else if (prevList.count > 0 && messages.length > 0 && !prevFirstStillPresent) {
      // The list was replaced (e.g. the first history page) — show the latest.
      el.scrollTop = el.scrollHeight
    } else if (messages.length > prevList.count && prevList.count > 0 && firstId !== prevList.firstId) {
      // Prepend: everything the reader was looking at moved down by the height
      // of the inserted content, so shift scrollTop by the same delta.
      el.scrollTop = prevScroll.scrollTop + (el.scrollHeight - prevScroll.scrollHeight)
    } else if (messages.length > prevList.count && distanceFromBottom <= NEAR_BOTTOM_PX) {
      el.scrollTop = el.scrollHeight
    }

    persisted.current = messages.some((m) => !m.not_persisted)
    scrollRef.current = readMetrics(el)
    listRef.current = { count: messages.length, firstId }
    acknowledge(el)
  }, [messages, acknowledge, visible])

  // Keep the latest line visible as the composer grows, without pulling
  // someone reading older messages away from their scroll position.
  useLayoutEffect(() => {
    const el = messagesContainerRef.current
    if (!visible || !el || typeof ResizeObserver === 'undefined') return
    const resize = new ResizeObserver(() => {
      const previous = scrollRef.current
      if (previous.scrollHeight - previous.scrollTop - previous.clientHeight <= NEAR_BOTTOM_PX)
        el.scrollTop = el.scrollHeight
      scrollRef.current = readMetrics(el)
      acknowledge(el)
    })
    resize.observe(el)
    return () => resize.disconnect()
  }, [visible, acknowledge])

  const handleScroll = useCallback(() => {
    const el = messagesContainerRef.current
    if (!el || !visible) return
    acknowledge(el)
    const metrics = readMetrics(el)
    scrollRef.current = metrics
    if (metrics.scrollTop <= NEAR_TOP_PX && hasMoreHistory && !loadingOlder) {
      onLoadOlder?.()
    }
  }, [hasMoreHistory, loadingOlder, onLoadOlder, visible, acknowledge])

  return (
    <div className="flex flex-col flex-1 min-w-0">
      {controls && <ChatTools tools={tools} disabled={disabled} />}
      <div className="relative flex flex-1 min-h-16">
        <div className="sr-only" aria-live="polite" aria-atomic="true">
          {announcement}
        </div>
        {loadingOlder && (
          <p
            role="status"
            className="absolute top-0 left-0 right-0 z-10 py-1 bg-mocha-base/70 text-mocha-subtext0 text-xs text-center animate-pulse pointer-events-none"
          >
            {t('Loading older messages...', 'Загружаем историю…')}
          </p>
        )}
        <div
          ref={messagesContainerRef}
          onScroll={handleScroll}
          role="log"
          tabIndex={0}
          aria-label={t('Chat messages', 'Сообщения чата')}
          aria-live="off"
          className="absolute inset-0 overflow-y-auto overflow-x-hidden px-3 py-2 space-y-1.5 min-h-0"
        >
          {loadingHistory && (
            <p className="text-mocha-subtext0 text-xs text-center mt-4 animate-pulse">
              {t('Loading messages...', 'Загружаем сообщения…')}
            </p>
          )}
          {!loadingHistory && messages.length === 0 && (
            <p className="text-mocha-subtext0 text-xs text-center mt-4">
              {t('No messages yet', 'Здесь пока нет сообщений')}
            </p>
          )}
          <div style={{ fontSize: font }} className="space-y-2">
            {messages.map((msg, i) => (
              <Fragment key={messageKey(msg)}>
                {(!i ||
                  new Date(msg.created_at).toDateString() !==
                    new Date(messages[i - 1].created_at).toDateString()) && (
                  <div className="text-xs text-center py-1 text-mocha-subtext0">
                    {new Date(msg.created_at).toLocaleDateString(language, { dateStyle: 'long' })}
                  </div>
                )}
                <ChatRow
                  msg={msg}
                  tools={controls ? tools : undefined}
                  recipient={msg.mention_id ? people.get(msg.mention_id)?.displayName : undefined}
                  author={people.get(msg.author_id)?.displayName}
                  invite={first === msg}
                  onRetry={onRetry}
                  disabled={disabled}
                />
              </Fragment>
            ))}
          </div>
        </div>
        {unread > 0 && (
          <button
            className="primary absolute bottom-1 right-3 shadow-xl"
            onClick={() => {
              const el = messagesContainerRef.current
              if (el) {
                el.scrollTop = el.scrollHeight
                acknowledge(el)
              }
            }}
          >
            ↓ {unread} {t('new', 'новых')}
          </button>
        )}
      </div>
      {retryHistory && (
        <button className="btn" onClick={retryHistory}>
          {t('Retry loading history', 'Повторить загрузку истории')}
        </button>
      )}
      {typing.length > 0 && (
        <div className="text-mocha-teal text-xs truncate px-3" role="status">
          {typing
            .map((id) => people.get(id)?.displayName)
            .filter(Boolean)
            .join(', ')}{' '}
          {typing.length > 1 ? t('are typing…', 'печатают…') : t('is typing…', 'печатает…')}
        </div>
      )}
      <Composer
        onTyping={controls?.input}
        onSearch={controls && tools.openSearch}
        phraseTarget={phraseTarget}
        onSend={onSend}
        disabled={disabled}
      />
    </div>
  )
}
