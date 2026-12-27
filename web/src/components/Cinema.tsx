import type { Room } from 'livekit-client'
import { useContext, useEffect, useRef, useState } from 'react'

import { DelegationContext } from '../hooks/useDelegation'
import { useCinema, type Change } from '../hooks/useCinema'
import { testOutput } from '../services/output'
import { useText, usePreferences } from '../stores/preferences'
import { useStreamStore } from '../stores/streamStore'
import { Dialog } from './Common'
import { FilmPoll } from './FilmPoll'
import { FilmReactions } from './FilmReactions'

type Page = 'session' | 'poll' | 'problem' | 'confirm' | 'finish'
interface Props {
  room: Room | null
  setTheater: (on: boolean) => void
}

function clock(seconds: number) {
  return [Math.floor(seconds / 60), seconds % 60].map((n) => String(n).padStart(2, '0')).join(':')
}

export function Cinema({ room, setTheater }: Props) {
  const t = useText()
  const access = useContext(DelegationContext)
  const { view, seconds, send, disabled, error, offline, clear, sync } = useCinema()
  const [page, setPage] = useState<Page>()
  const [title, setTitle] = useState('')
  const [hideReactions, setHideReactions] = useState(false)
  const streamState = useStreamStore((s) => s.state)
  const [reason, setReason] = useState('')
  const [duration, setDuration] = useState(5)
  const phase = view?.phase
  const last = useRef<string>()
  useEffect(() => {
    if (!phase || offline) return
    if (phase === 'watching' && last.current !== phase && usePreferences.getState().autoTheater) setTheater(true)
    if (phase === 'ended' && last.current !== 'ended') setTheater(false)
    if (last.current !== phase && last.current) setPage((p) => (p === 'confirm' || p === 'finish' ? undefined : p))
    last.current = phase
  }, [phase, setTheater, offline])

  const me = view?.people.find((p) => p.self)
  if (!view || !phase || !me)
    return (
      <div className="cinema-bar">
        <button className="btn" onClick={() => void sync()}>
          {t('Sync cinema', 'Обновить киносеанс')}
        </button>
      </div>
    )
  const host = me.host
  const lobby = phase === 'lobby' || phase === 'ended'
  const intermission = phase === 'break' || phase === 'waiting'
  const live = phase === 'watching'
  const checking = phase === 'checking'
  const required = checking ? 'ready' : 'returned'
  const ready = view.people.filter((p) => p.status === required).length
  const everyone = ready === view.people.length
  const requests = view.people.filter((p) => p.request)
  const reports = view.people.filter((p) => p.issue)
  const hostGone = !view.people.some((p) => p.host)
  const labels = {
    lobby: t('Lobby', 'Зал ожидания'),
    checking: t('Ready check', 'Проверка готовности'),
    countdown: seconds ? t('Starting in', 'До старта') : t('Waiting for confirmation', 'Ждём подтверждения'),
    watching: t('Watching', 'Просмотр'),
    break: seconds ? t('Intermission', 'Антракт') : t('Waiting for owner', 'Ждём владельца'),
    waiting: t('Waiting for owner', 'Ждём владельца'),
    ended: hostGone
      ? t('Owner left · Film ended', 'Владелец вышел · Фильм завершён')
      : t('Film ended', 'Фильм завершён'),
  }
  const status = {
    '': t('Waiting', 'Ожидаем'),
    ready: t('Ready', 'Готов'),
    minute: t('One minute', 'Нужна минута'),
    silent: t('No sound', 'Нет звука'),
    away: t('Away', 'Отошёл'),
    watching: t('Watching', 'Смотрю'),
    returned: t('Back', 'Я вернулся'),
  }
  const issues = {
    audio: t('No sound', 'Нет звука'),
    video: t('No picture', 'Нет картинки'),
    stutter: t('Freezing', 'Зависает'),
    '': '',
  }
  const caption = {
    session: t('Film session', 'Киносеанс'),
    poll: t('Next film', 'Следующий фильм'),
    problem: t('Playback help', 'Помощь с просмотром'),
    confirm: t('Continue without everyone?', 'Начать без всех?'),
    finish: t('End film?', 'Завершить фильм?'),
  }
  const prompt =
    phase === 'countdown'
      ? t('Start or resume the film manually in your source.', 'Запустите или продолжите фильм вручную в источнике.')
      : t('Pause the film manually in your source.', 'Поставьте фильм на паузу в источнике вручную.')
  const delegated = access.view?.state === 'accepted'
  const controlsSource = access.view?.can_broadcast
  const coordinate = phase === 'countdown'
    ? t('Ask the broadcaster to start or resume the film.', 'Попросите ведущего запустить или продолжить фильм.')
    : t('Ask the broadcaster to pause the film.', 'Попросите ведущего поставить фильм на паузу.')
  const failure =
    error === 'CINEMA_VERSION'
      ? t(
          'The group changed. Review the current answers and try again.',
          'Данные изменились. Проверьте ответы и повторите действие.'
        )
      : error === 'INVALID_CINEMA_ACTION'
        ? t('Check your input.', 'Проверьте введённые данные.')
        : t(
            'Action not confirmed. Check the session and try again.',
            'Действие не подтверждено. Проверьте состояние и повторите попытку.'
          )
  const warning = offline ? (
    <p role="status">{t('Reconnecting to session…', 'Восстанавливаем киносеанс…')}</p>
  ) : error ? (
    <button className="text-mocha-yellow text-left" aria-live="polite" onClick={clear}>
      {failure} ×
    </button>
  ) : null
  function open(next?: Page) {
    if (next === 'session' || next === 'poll') void sync()
    if (next === 'session' && view) setTitle(phase === 'ended' ? '' : view.title)
    clear()
    setPage(next)
  }
  async function apply(command: Change, next?: Page) {
    if (await send(command)) setPage(next)
  }
  const replies = checking
    ? (['ready', 'minute', 'silent'] as const)
    : intermission
      ? (['returned', 'away', 'silent'] as const)
      : live
        ? (['watching', 'away', 'silent'] as const)
        : []
  const answers = (
    <div className="flex flex-wrap gap-1">
      {replies.map((s) => (
        <button
          key={s}
          disabled={disabled}
          className="choice"
          aria-pressed={me.status === s}
          onClick={() => void apply({ action: 'status', value: s }, s === 'silent' ? 'problem' : page)}
        >
          {status[s]}
        </button>
      ))}
    </div>
  )
  const announcement =
    checking || intermission
      ? everyone && checking
        ? t('Everyone is ready', 'Все готовы')
        : (checking ? t('Ready', 'Готовы') : t('Back', 'Вернулись')) + ' · ' + ready + '/' + view.people.length
      : host && live && requests.length
        ? t('Break requests', 'Просят перерыв') + ' · ' + requests.length
        : ''
  const timer =
    view.deadline && seconds > 0 ? (
      <span role="timer" className="font-mono font-semibold text-mocha-yellow">
        {clock(seconds)}
      </span>
    ) : null
  const people = (
    <ul className="space-y-2">
      {view.people.map((p, i) => (
        <li className="flex flex-wrap justify-between gap-1 border-b border-mocha-surface0 pb-2 break-words" key={i}>
          <span className="min-w-0">
            {p.name}
            {p.self && t(' (you)', ' (вы)')}
            {p.host && t(' · Owner', ' · Владелец')}
          </span>
          <span className="text-mocha-teal">
            {status[p.status]}
            {p.request === 'asked' && t(' · Needs a break', ' · Просит перерыв')}
            {p.request === 'later' && t(' · After this scene', ' · После сцены')}
            {p.issue && ' · ' + issues[p.issue]}
          </span>
        </li>
      ))}
    </ul>
  )
  const sound = (
    <button className="btn" onClick={() => void testOutput()}>
      {t('Test sound', 'Проверить звук')}
    </button>
  )
  const report = (
    <button className="btn" onClick={() => open('problem')}>
      {t('Playback problem', 'Проблема с просмотром')}
    </button>
  )
  const later = (
    <button className="btn" disabled={disabled} onClick={() => void send({ action: 'later' })}>
      {t('After this scene', 'После сцены')}
    </button>
  )
  const cancel = (
    <button className="btn" disabled={disabled} onClick={() => void apply({ action: 'cancel' })}>
      {t('Cancel countdown', 'Отменить отсчёт')}
    </button>
  )
  const countdown = (
    <button
      className="primary"
      disabled={disabled}
      onClick={() => (everyone ? void apply({ action: 'countdown' }) : open('confirm'))}
    >
      {everyone ? t('Start countdown', 'Начать отсчёт') : t('Start without everyone', 'Начать без всех')}
    </button>
  )
  const breaks = (
    <div className="space-y-3">
      <p className="hint">{delegated ? coordinate : controlsSource ? prompt : null}</p>
      {live && (
        <label className="block">
          {t('Break reason (optional)', 'Причина перерыва (необязательно)')}
          <input className="field" maxLength={100} value={reason} onChange={(e) => setReason(e.target.value)} />
        </label>
      )}
      <div className="flex gap-2">
        {[5, 10, 15].map((n) => (
          <button key={n} className="choice" aria-pressed={duration === n} onClick={() => setDuration(n)}>
            {n} {t('min', 'мин')}
          </button>
        ))}
      </div>
      <div className="flex flex-wrap gap-2">
        {live ? (
          <button
            className="primary"
            onClick={async () => {
              if (await send({ action: 'break', value: reason, minutes: duration })) {
                setReason('')
                setPage(undefined)
              }
            }}
          >
            {t('Start break', 'Начать антракт')}
          </button>
        ) : (
          <button className="btn" onClick={() => void apply({ action: 'extend', minutes: duration })}>
            {t('Extend break', 'Продлить антракт')}
          </button>
        )}
        {phase === 'break' && (
          <button className="primary" onClick={() => void apply({ action: 'return' })}>
            {t('End break early', 'Завершить антракт досрочно')}
          </button>
        )}
      </div>
    </div>
  )
  return (
    <div className={'cinema-stage ' + (live ? 'cinema-live' : '')}>
      <div className="cinema-bar">
        <button className="btn max-w-[min(100%,22rem)] truncate" onClick={() => open('session')}>
          {caption.session} · {labels[phase]}
          {view.title && ' · ' + view.title}
        </button>
        {timer}
        {announcement && (
          <span role="status" className="text-mocha-teal">
            {announcement}
          </span>
        )}
        {reports.length > 0 && host && (
          <button className="btn text-mocha-yellow" onClick={() => open('session')}>
            {t('Issues', 'Проблемы')} · {reports.length}
          </button>
        )}
        {intermission && view.reason && <span className="max-w-full truncate">{view.reason}</span>}
        {lobby && sound}
        {lobby && host && (
          <button className="primary" onClick={() => open('session')}>
            {t('Prepare film', 'Подготовить фильм')}
          </button>
        )}
        {(checking || intermission) && answers}
        {host && (checking || phase === 'waiting') && countdown}
        {host && phase === 'countdown' && cancel}
        {phase === 'countdown' && (controlsSource || (host && delegated)) && (
          <span role="status">{controlsSource ? prompt : coordinate}</span>
        )}
        {intermission && delegated && controlsSource && <span role="status">{prompt}</span>}
        {phase === 'ended' && (access.view?.state === 'revoking' || !access.view) && (
          <span role="status">{t('Waiting for broadcast stop confirmation', 'Ждём подтверждения остановки эфира')}</span>
        )}
        {host && live && requests.some((p) => p.request === 'asked') && later}
        {live && host && (
          <button className="btn" onClick={() => open('session')}>
            {t('Intermission', 'Антракт')}
          </button>
        )}
        {live && !host && (
          <>
            <button
              className="btn"
              disabled={disabled}
              onClick={() => void send({ action: me.request ? 'withdraw' : 'request' })}
            >
              {me.request ? t('Withdraw request', 'Отозвать запрос') : t('Request break', 'Попросить перерыв')}
            </button>
            {me.request === 'later' && <span role="status">{t('After this scene', 'После сцены')}</span>}
          </>
        )}
        {phase !== 'ended' && report}
        {(host || view.poll) && (
          <button className="btn" onClick={() => open('poll')}>
            {view.poll?.totals
              ? t('Poll results', 'Итоги опроса')
              : view.poll
                ? t('Vote', 'Голосовать')
                : caption.poll}
          </button>
        )}
        {live && <FilmReactions room={offline ? null : room} hidden={hideReactions} setHidden={setHideReactions} />}
        {!page && warning}
      </div>
      {live && host && (requests.some((p) => p.request === 'asked') || reports.length > 0) && (
        <span className="cinema-alert btn" role="status">
          {t('Requests', 'Обращения')} · {requests.filter((p) => p.request === 'asked').length + reports.length}
        </span>
      )}
      {live && !host && me.request === 'later' && (
        <span className="cinema-alert btn" role="status">
          {t('After this scene', 'После сцены')}
        </span>
      )}
      {page && (
        <Dialog title={caption[page]} close={() => open()}>
          {warning}
          <fieldset disabled={disabled} className="min-w-0 space-y-4">
            {page === 'poll' && <FilmPoll host={host} poll={view.poll} send={send} />}
            {page === 'confirm' && (
              <>
                <p>
                  {t(
                    'Some people are still waiting. Start the ten-second countdown anyway?',
                    'Не все готовы. Начать десятисекундный отсчёт?'
                  )}
                </p>
                {people}
                <button className="primary" onClick={() => void apply({ action: 'countdown', confirm: true })}>
                  {t('Start anyway', 'Всё равно начать')}
                </button>
              </>
            )}
            {page === 'finish' && (
              <>
                <p>
                  {t(
                    'The broadcast and any delegation will end. The room stays open for discussion.',
                    'Эфир остановится, передача прав отменится. Комната останется открытой для обсуждения.'
                  )}
                </p>
                <button
                  className="danger"
                  onClick={async () => {
                    if (await send({ action: 'finish' })) {
                      setPage(undefined)
                      access.change('sync')
                    }
                  }}
                >
                  {t('End film and stop broadcast', 'Завершить фильм и остановить эфир')}
                </button>
              </>
            )}
            {page === 'problem' && (
              <>
                <p>
                  {t(
                    'Check local pause, broadcast mute and volume. Check the output in Audio and inspect the connection indicator for incoming tracks.',
                    'Проверьте локальную паузу, звук и громкость эфира. Проверьте выход в разделе «Звук» и получаемые дорожки по индикатору связи.'
                  )}
                </p>
                {sound}
                {access.view?.can_broadcast && (
                  <p>
                    {t(
                      'Check your source, separate audio capture and preview in OBS.',
                      'Проверьте источник, раздельный захват звука и предпросмотр в OBS.'
                    )}
                  </p>
                )}
                {host && access.view?.state === 'accepted' && (
                  <p>
                    {t(
                      'Ask the broadcaster to check their OBS preview.',
                      'Попросите ведущего эфира проверить предпросмотр в OBS.'
                    )}
                  </p>
                )}
                {!host && (
                  <>
                    <p>{t('Report to owner', 'Сообщить владельцу')}</p>
                    <div className="flex gap-2 flex-wrap">
                      {(['audio', 'video', 'stutter'] as const).map((value) => (
                        <button
                          key={value}
                          className="btn"
                          aria-pressed={me.issue === value}
                          onClick={() => void apply({ action: 'issue', value })}
                        >
                          {issues[value]}
                        </button>
                      ))}
                    </div>
                    {me.issue && (
                      <button className="btn" onClick={() => void apply({ action: 'issue', value: '' })}>
                        {t('Resolved', 'Проблема решена')}
                      </button>
                    )}
                  </>
                )}
              </>
            )}
            {page === 'session' && (
              <>
                <p className="font-semibold text-mocha-teal break-words">
                  {labels[phase]} {timer} {view.title}
                </p>
                {announcement && <p role="status">{announcement}</p>}
                {intermission && view.reason && <p className="break-words">{view.reason}</p>}
                {lobby && host && (
                  <>
                    <label className="block">
                      {t('Film title', 'Название фильма')}
                      <input
                        className="field"
                        value={title}
                        onChange={(e) => setTitle(e.target.value)}
                        maxLength={80}
                      />
                    </label>
                    <div className="flex flex-wrap gap-2">
                      <button
                        className="btn"
                        disabled={!title.trim()}
                        onClick={() => void apply({ action: 'title', value: title })}
                      >
                        {t('Propose film', 'Предложить фильм')}
                      </button>
                      <button className="primary" onClick={() => void apply({ action: 'collect', value: title })}>
                        {t('Check readiness', 'Собрать готовность')}
                      </button>
                    </div>
                  </>
                )}
                {answers}
                {live && host && requests.some((p) => p.request === 'asked') && later}
                {host && (live || intermission) && breaks}
                {host && phase === 'countdown' && cancel}
                {host && (checking || phase === 'waiting') && countdown}
                {people}
                {host && phase !== 'ended' && (
                  <button
                    className="danger"
                    disabled={['PROVISIONING', 'STOPPING'].includes(streamState)}
                    onClick={() => open('finish')}
                  >
                    {t('End film', 'Завершить фильм')}
                  </button>
                )}
              </>
            )}
          </fieldset>
        </Dialog>
      )}
    </div>
  )
}
