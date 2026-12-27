import { useEffect, useRef, useState } from 'react'

import type { useSessionRestore } from '../hooks/useSessionRestore'
import { api, ApiError } from '../services/api'
import { savePreferences, usePreferences, useText } from '../stores/preferences'
import type { RoomMode, RoomPreview } from '../types'
import { inviteCode } from '../utils/inviteLink'
import { Choice, Failure, Settings } from './Common'

interface Props {
  displayName: string
  setDisplayName: (value: string) => void
  inviteToken: string
  setInviteToken: (value: string) => void
  showJoin: boolean
  setShowJoin: (value: boolean) => void
  adminToken: string
  setAdminToken: (value: string) => void
  adminUnlocked: boolean
  showAdminInput: boolean
  setShowAdminInput: (value: boolean) => void
  adminError: string
  sessionError: string
  notice: string
  isRestoringSession: boolean
  recovery?: ReturnType<typeof useSessionRestore>['recovery']
  createRoom: (details: { name: string; mode: RoomMode }, playing: boolean, remember: boolean) => void
  joinRoom: (playing: boolean, remember: boolean) => void
  unlockAdmin: () => void
  pending?: boolean
  failureCode?: string
  cancel?: () => void
  clearError?: () => void
}

function usePreview(code: string) {
  const [retry, setRetry] = useState(0)
  const [result, setResult] = useState<{ code: string; room?: RoomPreview; error?: string }>()
  useEffect(() => {
    if (!code) {
      setResult(undefined)
      return
    }
    let stale = false
    const timer = setTimeout(async () => {
      try {
        const room = await api.previewRoom(code)
        if (!stale) setResult({ code, room })
      } catch (e) {
        if (!stale) setResult({ code, error: e instanceof ApiError ? e.code || 'unknown' : 'network' })
      }
    }, 250)
    return () => {
      stale = true
      clearTimeout(timer)
    }
  }, [code, retry])
  return {
    ...(result?.code === code ? result : {}),
    refresh: () => {
      setResult(undefined)
      setRetry((n) => n + 1)
    },
  }
}

function ViewHint({ owner, cinema, playing }: { owner: boolean; cinema: boolean; playing: boolean }) {
  const t = useText()
  if (cinema) {
    return owner
      ? t(
          'Watch the movie and talk with everyone. If you’re streaming the movie, you can turn on the sound in the player.',
          'Смотрите фильм и общайтесь со всеми. Если вы транслируете фильм, звук эфира можно включить в плеере.'
        )
      : t('Movie and voices. Alerts off by default.', 'Фильм и голоса. Уведомления по умолчанию без звука.')
  }
  if (playing) {
    return owner
      ? t(
          'You can broadcast and talk with everyone. Stream playback is off on your device.',
          'Вы можете вести трансляцию и общаться с участниками. Просмотр эфира на вашем устройстве отключён.'
        )
      : t(
          'You can talk with everyone. Stream playback is off on your device.',
          'Вы можете общаться с участниками. Просмотр эфира на вашем устройстве отключён.'
        )
  }
  return owner
    ? t(
        'You’ll see the stream and hear everyone. You can turn on the sound for your own stream in the player.',
        'Вы будете видеть эфир и слышать собеседников. Звук собственного эфира можно включить в плеере.'
      )
    : t('Stream and voices.', 'Эфир и разговор.')
}

export function LandingScreen(p: Props) {
  const t = useText()
  const [name, setName] = useState('')
  const [stream, setStream] = useState(true)
  const [playing, setPlaying] = useState(false)
  const [remember, setRemember] = useState(() => !!usePreferences.getState().rememberedName)
  const guest = p.showJoin
  const owner = p.adminUnlocked
  const home = !guest && !owner && !p.showAdminInput
  const code = guest && !p.isRestoringSession ? inviteCode(p.inviteToken) : ''
  const { room, error, refresh } = usePreview(code)
  const full = room && room.participant_count >= room.capacity
  const mode = guest ? room?.mode : stream ? 'stream' : 'cinema'
  const modeName = mode === 'stream' ? t('Stream', 'Стрим') : t('Cinema', 'Кино')
  const nameInput = useRef<HTMLInputElement>(null)
  const firstInput = useRef<HTMLInputElement>(null)
  useEffect(() => {
    if (room || owner) nameInput.current?.focus()
    else firstInput.current?.focus()
  }, [room, guest, owner, p.showAdminInput])

  const notices: Record<string, string> = {
    'You have been disconnected from the room': 'Соединение с комнатой завершено',
    'You have been removed from the room by the owner': 'Владелец исключил вас из комнаты',
    'The room was closed by the owner': 'Владелец закрыл комнату',
    'The room is no longer available': 'Комната больше недоступна',
  }
  const tooLong = [...name.trim()].length > 80
  const ready = p.displayName.trim() && [...p.displayName.trim()].length <= 50
  const submit = () => {
    if (p.isRestoringSession || p.pending || home) return
    if (guest && room && !full && ready) p.joinRoom(playing, remember)
    else if (owner && ready && !tooLong)
      p.createRoom({ name: name.trim(), mode: stream ? 'stream' : 'cinema' }, playing, remember)
    else if (p.showAdminInput && !owner && p.adminToken.trim()) p.unlockAdmin()
  }
  return (
    <main className="lobby min-h-dvh grid place-items-center px-3 py-8">
      <div className="w-full max-w-md space-y-5">
        <header className="flex items-center justify-between gap-2">
          <h1 className="flex gap-2 items-center text-xl font-semibold tracking-tight">
            <svg width="32" height="32" viewBox="0 0 32 32" aria-hidden="true">
              <rect width="32" height="32" rx="10" fill="#cba6f7" />
              <path d="M7 14v4m6-10v16m6-13v10m6-7v4" stroke="#11111b" strokeWidth="3" strokeLinecap="round" />
            </svg>
            Corvoicer
          </h1>
          <Settings
            forget={() => {
              setRemember(false)
              p.setDisplayName('')
            }}
          />
        </header>
        <form
          className="panel space-y-5"
          onSubmit={(e) => {
            e.preventDefault()
            submit()
          }}
        >
          {p.recovery ? (
            <RecoveryPanel {...p.recovery} />
          ) : p.isRestoringSession ? (
            <p role="status">{t('Restoring session...', 'Восстанавливаем сеанс…')}</p>
          ) : (
            <>
              <h2 className="text-2xl font-semibold break-words">
                {home
                  ? t('Get together', 'Собраться вместе')
                  : guest
                    ? room
                      ? room.name || modeName
                      : t('Join with Invite', 'Войти по приглашению')
                    : t('Create Room', 'Создать комнату')}
              </h2>
              {home && (
                <>
                  <p className="hint">
                    {t(
                      'Play together, watch a stream or settle in for a movie.',
                      'Играйте командой, смотрите стримы или устройте вечер кино.'
                    )}
                  </p>
                  <button
                    type="button"
                    className="primary w-full py-3"
                    onClick={() => {
                      p.clearError?.()
                      p.setShowJoin(true)
                    }}
                  >
                    {t('Join with Invite', 'Войти по приглашению')}
                  </button>
                  <button
                    type="button"
                    className="btn w-full py-3"
                    onClick={() => {
                      p.clearError?.()
                      p.setShowAdminInput(true)
                    }}
                  >
                    {t('Create Room', 'Создать комнату')}
                  </button>
                </>
              )}
              <fieldset disabled={p.pending} className={home ? 'hidden' : 'space-y-4 min-w-0'}>
                {guest && !room && (
                  <label className="block">
                    {t('Invite link or code', 'Ссылка или код приглашения')}
                    <input
                      ref={firstInput}
                      type="password"
                      autoComplete="off"
                      className="field"
                      placeholder={t('Paste invite token', 'Вставьте приглашение')}
                      value={p.inviteToken}
                      onChange={(e) => {
                        p.setInviteToken(e.target.value)
                        p.clearError?.()
                        setPlaying(false)
                      }}
                    />
                  </label>
                )}
                {guest && p.inviteToken && !code && <Failure code="INVALID_TOKEN" />}
                {code && !room && !error && <p role="status">{t('Checking invitation…', 'Проверяем приглашение…')}</p>}
                {room && (
                  <p className="text-mocha-teal" role="status">
                    {modeName} · {room.participant_count}/{room.capacity} ·{' '}
                    {room.active_stream ? t('Broadcast slot reserved', 'Слот эфира занят') : t('Off air', 'Нет эфира')}
                  </p>
                )}
                {(error || full) && (
                  <>
                    <Failure code={error || 'ROOM_FULL'} />
                    <button type="button" className="btn" onClick={refresh}>
                      {t('Try again', 'Повторить')}
                    </button>
                  </>
                )}
                {p.showAdminInput && !owner && (
                  <>
                    <label className="block">
                      {t('Admin token for creation', 'Ключ для создания комнат')}
                      <input
                        ref={firstInput}
                        type="password"
                        className="field"
                        autoComplete="off"
                        value={p.adminToken}
                        onChange={(e) => p.setAdminToken(e.target.value)}
                      />
                    </label>
                    {p.adminError && (
                      <p role="alert" className="text-mocha-red">
                        {t(
                          p.adminError,
                          p.adminError === 'Validation failed'
                            ? 'Проверьте соединение и повторите попытку'
                            : 'Неверный ключ'
                        )}
                      </p>
                    )}
                    <button className="primary w-full" disabled={!p.adminToken.trim()}>
                      {t('Unlock', 'Продолжить')}
                    </button>
                  </>
                )}
                {(owner || room) && (
                  <>
                    <label className="block">
                      {t('Display name', 'Ваше имя')}
                      <input
                        ref={nameInput}
                        className="field"
                        autoComplete="off"
                        placeholder={t('Your display name', 'Как вас представить?')}
                        value={p.displayName}
                        onChange={(e) => p.setDisplayName(e.target.value)}
                      />
                    </label>
                    {[...p.displayName.trim()].length > 50 && (
                      <p role="alert">{t('Up to 50 characters', 'До 50 символов')}</p>
                    )}
                    <label className="flex items-center gap-2 hint">
                      <input
                        type="checkbox"
                        checked={remember}
                        onChange={(e) => {
                          setRemember(e.target.checked)
                          if (!e.target.checked) savePreferences({ rememberedName: '' })
                        }}
                      />
                      {t('Remember my name on this device', 'Запомнить имя на этом устройстве')}
                    </label>
                    {owner && (
                      <>
                        <label className="block">
                          {t('Room name (optional)', 'Название комнаты (необязательно)')}
                          <input
                            className="field"
                            placeholder={modeName}
                            value={name}
                            onChange={(e) => setName(e.target.value)}
                          />
                        </label>
                        {tooLong && <p role="alert">{t('Up to 80 characters', 'До 80 символов')}</p>}
                        <Choice
                          label={t('Room mode', 'Режим комнаты')}
                          options={[t('Stream', 'Стрим'), t('Cinema', 'Кино')]}
                          value={stream}
                          change={setStream}
                        />
                      </>
                    )}
                    {mode === 'stream' && (
                      <Choice
                        label={t('My view', 'Мой вид')}
                        options={[t('Playing', 'Играю'), t('Watching', 'Смотрю')]}
                        value={playing}
                        change={setPlaying}
                      />
                    )}
                    <p className="hint">
                      <ViewHint owner={owner} cinema={mode === 'cinema'} playing={playing} />{' '}
                      {t(
                        'Your microphone is off when you join. You can turn it on in the room.',
                        'При входе микрофон выключен. Вы сможете включить его в комнате.'
                      )}
                    </p>
                    <button
                      type="submit"
                      className="primary w-full py-3"
                      disabled={!ready || full || (owner && tooLong)}
                    >
                      {owner ? t('Create Room', 'Создать комнату') : t('Join Room', 'Войти')}
                    </button>
                  </>
                )}
                {!home && (
                  <button
                    className="btn w-full"
                    type="button"
                    onClick={() => {
                      p.cancel?.()
                      setName('')
                      setPlaying(false)
                      setStream(true)
                    }}
                  >
                    {t('Cancel', 'Отмена')}
                  </button>
                )}
              </fieldset>
              {p.pending && <p role="status">{t('Connecting…', 'Подключение…')}</p>}
              {home && p.notice && (
                <p role="status" className="text-mocha-yellow">
                  {t(p.notice, notices[p.notice] || p.notice)}
                </p>
              )}
              {p.sessionError && <Failure message={p.sessionError} code={p.failureCode} />}
            </>
          )}
        </form>
      </div>
    </main>
  )
}

function RecoveryPanel({ leaving, step, attempt, full, retry, forget }: NonNullable<Props['recovery']>) {
  const t = useText()
  const manual = step === 'manual'
  const failed = manual || step === 'backoff'
  const action = leaving ? t('Confirming exit', 'Подтверждаем выход') : t('Restoring session', 'Восстанавливаем сеанс')
  return (
    <section className="space-y-4">
      <h2 className="text-xl font-semibold" role="status">
        {failed
          ? leaving
            ? t('Exit not confirmed', 'Выход не подтверждён')
            : t('Session not restored', 'Сеанс не восстановлен')
          : action + (attempt > 1 ? ' · ' + attempt : '…')}
      </h2>
      {leaving && (
        <p className="text-mocha-yellow">
          {t(
            'Voice is disconnected. If you were broadcasting, stop OBS. Your broadcast may still be live.',
            'Голосовая связь отключена. Если вы вели эфир, остановите OBS. Трансляция может продолжаться.'
          )}
        </p>
      )}
      {failed && (
        <>
          <p>
            {full
              ? t(
                  'Room full. Try again when a spot opens.',
                  'В комнате нет мест. Повторите вход, когда кто-нибудь выйдет.'
                )
              : manual
                ? t('Check your connection and try again.', 'Проверьте соединение и повторите попытку.')
                : t('Retrying shortly…', 'Скоро повторим попытку…')}
          </p>
          {manual && (
            <button type="button" className="primary w-full" onClick={retry}>
              {leaving ? t('Retry exit', 'Повторить выход') : t('Retry connection', 'Повторить подключение')}
            </button>
          )}
          <p className="hint">
            {t(
              'Forgetting this session removes access on this device. It does not stop OBS or close the room.',
              'Если забыть сеанс, это устройство потеряет доступ. Комната останется открытой, а OBS может продолжить передачу.'
            )}
          </p>
          <button type="button" className="btn w-full" onClick={forget}>
            {t('Forget session', 'Забыть сеанс')}
          </button>
        </>
      )}
    </section>
  )
}
