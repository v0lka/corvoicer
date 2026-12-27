import { useCallback, useEffect, useRef, useState, type ComponentProps, type ReactNode } from 'react'

import { IconButton } from './IconButton'
import { messageKey, useChatStore } from '../stores/chatStore'
import { useText } from '../stores/preferences'
import { useStreamStore } from '../stores/streamStore'
import { useListening } from '../stores/listening'
import { useSpeech } from '../services/speech'
import { visibleText } from '../utils/chatText'
import { ChatPanel } from './ChatPanel'
import { Participants } from './Participants'
import { usePeople } from './Team'
import { Dialog, Settings } from './Common'

type Tab = 'chat' | 'people' | null
type Notices = 'all' | 'mentions' | 'counter' | 'off'
interface Props {
  header: ReactNode
  actions: ReactNode
  children: ReactNode
  tools: ReactNode
  chat: ComponentProps<typeof ChatPanel>
  theater: boolean
  toggleTheater?: () => void
  mic: boolean
}

function Overlays({ notices, speakers }: { notices: Notices; speakers: boolean }) {
  const t = useText()
  const people = usePeople()
  const recent = useChatStore((s) => s.recent)
  const speech = useSpeech((s) => s.speaker)
  const me = Array.from(people.values()).find((p) => p.isLocal)
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    setNow(Date.now())
    const timers = recent.map(({ at }) =>
      window.setTimeout(() => setNow(Date.now()), Math.max(0, at + 5001 - Date.now()))
    )
    return () => timers.forEach((timer) => clearTimeout(timer))
  }, [recent])
  const names = Array.from(people.values())
    .filter((p) => p.isSpeaking && !p.isMutedByOwner)
    .map((p) => p.displayName)
  if (speech) names.push(speech + ' · ' + t('speech', 'озвучка'))
  return (
    <div className="notices absolute top-3 left-3 right-3 z-10 pointer-events-none space-y-1">
      {speakers && names.length > 0 && (
        <p className="w-fit max-w-full truncate rounded-xl bg-mocha-crust/95 text-mocha-teal px-3 py-2">
          {t('Speaking', 'Говорит')} · {names.join(', ')}
        </p>
      )}
      {recent.map(({ msg, at }) => {
        const text = visibleText(msg.text).trim()
        if (now - at >= 5000 || notices === 'counter' || notices === 'off') return null
        if (notices === 'mentions' && (!me || msg.mention_id !== me.identity)) return null
        return (
          <p
            key={messageKey(msg)}
            className="w-fit max-w-full truncate rounded-xl bg-mocha-crust/95 text-mocha-text px-3 py-2"
          >
            <b className="text-mocha-teal">{people.get(msg.author_id)?.displayName ?? msg.display_name}</b> ·{' '}
            {text || t('Spoiler', 'Спойлер')}
          </p>
        )
      })}
    </div>
  )
}

function useAutoHide(enabled: boolean, locked: boolean, mic: boolean) {
  const [idle, setIdle] = useState(false)
  const [warning, setWarning] = useState(false)
  useEffect(() => {
    let timer: number
    function wake(event?: Event) {
      // Keep the idle chat button mounted until its click is delivered.
      if (event?.target instanceof Element && event.target.closest('[data-unread]')) return
      clearTimeout(timer)
      setIdle(false)
      setWarning(false)
      if (!enabled || locked) return
      const hide = () => {
        if (
          document.querySelector(
            'dialog[open], .cinema-bar :focus-visible, [data-chrome] :focus-visible, [data-chrome] input:focus, [data-chrome] select:focus'
          )
        ) {
          timer = window.setTimeout(hide, 500)
          return
        }
        if (mic) {
          setWarning(true)
          timer = window.setTimeout(() => {
            setWarning(false)
            setIdle(true)
          }, 3000)
        } else setIdle(true)
      }
      timer = window.setTimeout(hide, 3000)
    }
    wake()
    if (!enabled) return
    const events = ['pointermove', 'pointerdown', 'keydown', 'focusin', 'focusout', 'wheel']
    events.forEach((event) => document.addEventListener(event, wake, true))
    return () => {
      clearTimeout(timer)
      events.forEach((event) => document.removeEventListener(event, wake, true))
    }
  }, [enabled, locked, mic])
  return { idle, warning }
}

export function RoomDeck({ header, actions, children, tools, chat, theater, toggleTheater, mic }: Props) {
  const t = useText()
  const deck = useRef<HTMLDivElement>(null)
  const [full, setFull] = useState(false)
  const panel = useRef<HTMLElement>(null)
  const [narrow, setNarrow] = useState(() => window.matchMedia?.('(max-width: 899px)').matches ?? false)
  const [normal, setNormal] = useState<Tab>(narrow ? null : 'chat')
  const [wide, setWide] = useState<Tab>(null)
  const [overlay, setOverlay] = useState<Tab>(null)
  const [width, setWidth] = useState(384)
  const [overlayWidth, setOverlayWidth] = useState(384)
  const panelWidth = theater || full ? overlayWidth : width
  const [options, setOptions] = useState(false)
  const cinema = useListening((s) => s.mode === 'cinema')
  const name = useListening((s) => s.name)
  const modeName = cinema ? t('Cinema', 'Кино') : t('Stream', 'Стрим')
  const [notices, setNotices] = useState<Notices>(cinema ? 'counter' : 'all')
  const [speakers, setSpeakers] = useState(!cinema)
  const unread = useChatStore((s) => s.unread)
  const tab = full ? overlay : theater ? wide : normal
  const change = full ? setOverlay : theater ? setWide : setNormal
  const hasFrame = useStreamStore((s) => s.hasFrame)
  const immersive = full || (theater && hasFrame)
  const { idle, warning } = useAutoHide(immersive, !!tab || options, mic)
  const [failure, setFailure] = useState(false)
  const toggle = useCallback(async () => {
    try {
      if (document.fullscreenElement) await document.exitFullscreen()
      else await deck.current?.requestFullscreen()
    } catch {
      setFailure(true)
    }
  }, [])
  useEffect(() => {
    const query = window.matchMedia?.('(max-width: 899px)')
    const resize = () => setNarrow(query?.matches ?? false)
    const sync = () => {
      setFull(document.fullscreenElement === deck.current)
      setOverlay(null)
      setOptions(false)
      setFailure(false)
    }
    document.addEventListener('fullscreenchange', sync)
    query?.addEventListener('change', resize)
    return () => {
      document.removeEventListener('fullscreenchange', sync)
      query?.removeEventListener('change', resize)
    }
  }, [])
  useEffect(() => {
    setWide(null)
  }, [theater])
  useEffect(() => {
    const host = deck.current
    if (!host || typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver((entries) => {
      for (const { target } of entries)
        host.style.setProperty(
          target.tagName === 'HEADER' ? '--header-size' : '--footer-size',
          (target as HTMLElement).offsetHeight + 'px'
        )
    })
    host.querySelectorAll('.room-header,.room-tools').forEach((el) => observer.observe(el))
    return () => observer.disconnect()
  }, [])
  const resize = (n: number) => (theater || full ? setOverlayWidth : setWidth)(Math.min(600, Math.max(300, n)))
  const openPanel = (next: Tab) => {
    change(next)
    requestAnimationFrame(() => {
      if (!next) deck.current?.querySelector<HTMLButtonElement>('[data-open-chat]')?.focus()
      else if (next === 'people') panel.current?.querySelector<HTMLElement>('[aria-pressed=true]')?.focus()
      else panel.current?.querySelector<HTMLTextAreaElement>('[data-chat-input]')?.focus()
    })
  }
  const chatLabel = t('Chat', 'Чат') + (unread ? ' · ' + unread : '')
  const fullLabel = full ? t('Exit fullscreen', 'Свернуть экран') : t('Fullscreen', 'На весь экран')
  return (
    <div
      data-player
      ref={deck}
      className={'room-deck ' + (immersive ? 'is-immersive ' : '') + (idle ? 'is-idle' : '')}
    >
      <header data-chrome className="room-header">
        {!full && (
          <h1 className="room-heading truncate text-lg font-semibold" title={name || undefined}>
            <span className="text-mocha-mauve">{modeName}</span>
            {name && ' · ' + name}
          </h1>
        )}
        <div className="room-options">
          {!full && header}
          <div
            hidden={!!tab}
            className={tab ? undefined : 'tool-group'}
            role="group"
            aria-label={t('Conversation', 'Общение')}
          >
            <IconButton
              data-open-chat
              icon="chat"
              label={chatLabel}
              shortcut="chat"
              badge={unread > 0 ? (unread > 99 ? '99+' : String(unread)) : undefined}
              onClick={() => openPanel('chat')}
            />
            <IconButton icon="people" label={t('People', 'Участники')} onClick={() => openPanel('people')} />
          </div>
          <div className="tool-group" role="group" aria-label={t('Display and settings', 'Вид и настройки')}>
            {!full && toggleTheater && (
              <IconButton
                icon="theater"
                shortcut="theater"
                label={t('Theater', 'Кинотеатр')}
                aria-pressed={theater}
                onClick={toggleTheater}
              />
            )}
            {document.fullscreenEnabled && (
              <IconButton
                data-fullscreen
                shortcut="fullscreen"
                icon={full ? 'shrink' : 'expand'}
                label={fullLabel}
                onClick={toggle}
              />
            )}
            {full && (
              <IconButton
                icon="layers"
                label={t('Overlays', 'Поверх видео')}
                aria-haspopup="dialog"
                onClick={() => setOptions(true)}
              />
            )}
            {!full && <Settings />}
          </div>
        </div>
        {actions}
        {failure && (
          <button className="btn" onClick={() => setFailure(false)}>
            {t('Fullscreen unavailable', 'Полный экран недоступен')} ×
          </button>
        )}
      </header>
      <main className="flex flex-1 relative min-h-0">
        <section className="flex flex-1 flex-col min-w-0 min-h-0 relative">
          {children}
          {full && <Overlays speakers={speakers} notices={notices} />}
          {idle && notices !== 'off' && unread > 0 && (
            <button data-unread className="btn absolute top-3 right-3 z-10" onClick={() => openPanel('chat')}>
              {chatLabel}
            </button>
          )}
          {warning && (
            <p
              role="alert"
              className="absolute inset-x-4 bottom-1/3 text-center bg-mocha-yellow text-mocha-crust p-3 z-20 rounded-lg"
            >
              {t('Microphone stays live when controls hide.', 'Панель скроется. Микрофон останется включён.')}
            </p>
          )}
          <footer data-chrome className="room-tools">
            {tools}
          </footer>
        </section>
        <aside
          ref={panel}
          aria-label={t('Side panel', 'Боковая панель')}
          className={tab ? 'room-side' : 'hidden'}
          style={{ width: panelWidth }}
        >
          {!narrow && (
            <div
              role="separator"
              aria-label={t('Panel width', 'Ширина панели')}
              aria-orientation="vertical"
              aria-valuenow={panelWidth}
              aria-valuemin={300}
              aria-valuemax={600}
              tabIndex={0}
              className="absolute top-0 bottom-0 -left-1 w-2 cursor-col-resize touch-none hover:bg-mocha-mauve focus-visible:bg-mocha-mauve z-10"
              onPointerDown={(e) => e.currentTarget.setPointerCapture(e.pointerId)}
              onPointerMove={(e) => {
                if (e.currentTarget.hasPointerCapture(e.pointerId))
                  resize(deck.current!.getBoundingClientRect().right - e.clientX)
              }}
              onDoubleClick={() => resize(384)}
              onKeyDown={(e) => {
                const sizes: Record<string, number> = {
                  ArrowLeft: panelWidth + 16,
                  ArrowRight: panelWidth - 16,
                  Home: 300,
                  End: 600,
                  Enter: 384,
                }
                if (Object.hasOwn(sizes, e.key)) {
                  e.preventDefault()
                  resize(sizes[e.key])
                }
              }}
            />
          )}
          <div className="flex items-center gap-2 p-2 border-b border-mocha-surface0">
            <div className="tool-group flex-1" role="group" aria-label={t('Panel content', 'Раздел панели')}>
              <button className="choice flex-auto px-2" aria-pressed={tab === 'chat'} onClick={() => change('chat')}>
                {chatLabel}
              </button>
              <button className="choice flex-auto px-2" aria-pressed={tab === 'people'} onClick={() => change('people')}>
                {t('People', 'Участники')}
              </button>
            </div>
            <div className="tool-group shrink-0" role="group" aria-label={t('Panel layout', 'Вид панели')}>
              {!narrow && panelWidth !== 384 && (
                <IconButton
                  icon="reset"
                  label={t('Reset width', 'Сбросить ширину')}
                  onClick={() => resize(384)}
                />
              )}
              <IconButton
                icon="collapse"
                label={t('Collapse panel', 'Свернуть панель')}
                onClick={() => openPanel(null)}
              />
            </div>
          </div>
          <div className={tab === 'chat' ? 'flex flex-1 overflow-auto' : 'hidden'}>
            <ChatPanel {...chat} visible={tab === 'chat'} />
          </div>
          {tab === 'people' && (
            <div className="overflow-auto p-2" tabIndex={0}>
              <Participants />
            </div>
          )}
        </aside>
      </main>
      {options && (
        <Dialog title={t('Overlays', 'Поверх видео')} close={() => setOptions(false)}>
          <label className="block">
            <input type="checkbox" checked={speakers} onChange={(e) => setSpeakers(e.target.checked)} />{' '}
            {t('Show speakers', 'Показывать говорящих')}
          </label>
          <label className="block">
            {t('New messages', 'Новые сообщения')}
            <select className="field" value={notices} onChange={(e) => setNotices(e.target.value as Notices)}>
              <option value="all">{t('Last three for five seconds', 'Три последних на пять секунд')}</option>
              <option value="mentions">{t('Mentions only', 'Только упоминания')}</option>
              <option value="counter">{t('Counter only', 'Только счётчик')}</option>
              <option value="off">{t('Off', 'Выключено')}</option>
            </select>
          </label>
        </Dialog>
      )}
    </div>
  )
}
