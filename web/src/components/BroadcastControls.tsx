import { useEffect, useRef, useState } from 'react'
import type { RemoteTrack } from 'livekit-client'

import { useListening } from '../stores/listening'
import { useParticipantStore } from '../stores/participantStore'
import { useStreamStore } from '../stores/streamStore'
import { useText } from '../stores/preferences'
import { elapsed, signalLabel } from '../utils/broadcast'
import { Dialog } from './Common'
import { Delegation } from './Delegation'

function CopyField({ label, value, secret = false }: { label: string; value: string; secret?: boolean }) {
  const t = useText()
  const [revealed, setRevealed] = useState(false)
  const [result, setResult] = useState<'manual' | 'copied'>()
  const field = useRef<HTMLInputElement>(null)
  const hidden = secret && !revealed
  async function copy() {
    try {
      await navigator.clipboard.writeText(value)
      setResult('copied')
    } catch {
      setResult('manual')
      if (!hidden) field.current?.select()
    }
  }
  return (
    <div className="space-y-2">
      <label className="block">
        {label}
        <input
          className="field font-mono"
          autoComplete="off"
          ref={field}
          readOnly
          value={hidden ? '••••••••' : value}
          onFocus={(e) => e.target.select()}
        />
      </label>
      <div className="flex flex-wrap gap-2">
        {secret && (
          <button className="btn" onClick={() => setRevealed(!revealed)}>
            {hidden ? t('Show token', 'Показать токен') : t('Hide token', 'Скрыть токен')}
          </button>
        )}
        <button className="btn" onClick={copy}>
          {t('Copy ', 'Скопировать ') + label}
        </button>
      </div>
      <span role="status" className="hint">
        {result === 'copied'
          ? t('Copied', 'Скопировано')
          : result === 'manual'
            ? t(
                'Reveal and select the value to copy manually.',
                'Откройте и выделите значение для ручного копирования.'
              )
            : null}
      </span>
    </div>
  )
}

function Preview({ video }: { video: RemoteTrack | null }) {
  const ref = useRef<HTMLVideoElement>(null)
  const t = useText()
  useEffect(() => {
    useStreamStore.setState({ preview: true })
    return () => useStreamStore.setState({ preview: false })
  }, [])
  useEffect(() => {
    const el = ref.current
    if (!el || !video) return
    video.attach(el)
    return () => {
      video.detach(el)
    }
  }, [video])
  return video ? (
    <video ref={ref} autoPlay playsInline muted className="w-full aspect-video rounded-xl bg-mocha-crust" />
  ) : (
    <p role="status">{t('Waiting for video', 'Ожидаем видео')}</p>
  )
}

interface Props {
  video: RemoteTrack | null
  audio: RemoteTrack | null
  canBroadcast: boolean
  disabled: boolean
  onStartStream: () => void
  onStopStream: () => void
  onCheck: () => void
}
export function BroadcastControls({
  video,
  audio,
  canBroadcast,
  disabled,
  onStartStream,
  onStopStream,
  onCheck,
}: Props) {
  const t = useText()
  const { expires, playing } = useListening()
  const {
    state,
    streamSessionId,
    whipInfo,
    error,
    waitingSince,
    sourceSince,
    previewOff,
    paused,
    audioBlocked,
    hasFrame,
  } = useStreamStore()
  const [open, setOpen] = useState(false)
  const [preview, setPreview] = useState(false)
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    if (!streamSessionId || !canBroadcast) setPreview(false)
    if (!canBroadcast) setOpen(false)
  }, [streamSessionId, canBroadcast])
  const others = useParticipantStore((s) => Array.from(s.participants.values()).filter((p) => !p.isLocal).length)
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(timer)
  }, [])
  const end = Date.parse(expires)
  const soon = end - now <= 900000
  const status =
    preview && streamSessionId
      ? video
        ? t('Silent video test', 'Проверка видео без звука')
        : t('Waiting for video', 'Ожидаем видео')
      : error === 'start'
        ? t('Preparation failed', 'Ошибка подготовки')
        : signalLabel(
            {
              state,
              playing,
              previewOff,
              paused,
              blocked: audioBlocked,
              video: !!video,
              frame: hasFrame,
              audio: !!audio,
            },
            t
          )
  const busy = disabled || state === 'STOPPING' || state === 'PROVISIONING'
  const close = () => {
    setPreview(false)
    setOpen(false)
  }
  const timing = (
    <span className="tabular-nums">
      {sourceSince
        ? elapsed(sourceSince, now)
        : state === 'AWAITING_STREAM' && waitingSince
          ? elapsed(waitingSince, now)
          : null}
    </span>
  )
  return (
    <>
      <div className="room-summary">
        <div role="group" aria-label={t('Room details', 'О комнате')} className="room-details">
          <span className="text-sm text-mocha-subtext1">
            {t('Others in room', 'Других в комнате')} · {others}
          </span>
          {Number.isFinite(end) && (
            <span
              className={soon ? 'text-mocha-yellow font-semibold' : 'text-sm text-mocha-subtext1'}
              role={soon ? 'alert' : undefined}
            >
              {end <= now
                ? t('Room expired', 'Время комнаты истекло')
                : soon
                  ? t('Room ends within 15 min', 'До конца комнаты ≤ 15 мин')
                  : t('Room until', 'Комната до')}{' '}
              · {new Date(end).toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'short' })}
            </span>
          )}
        </div>
        <div role="group" aria-label={t('Broadcast', 'Эфир')} className="flex flex-wrap items-center gap-3 min-w-0">
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-x-2 text-sm text-mocha-teal">
              <span role="status">{status}</span>
              {timing}
            </div>
            <Delegation />
          </div>
          {canBroadcast && (
            <button className="primary" onClick={() => setOpen(true)}>
              {streamSessionId ? t('Manage broadcast', 'Управление эфиром') : t('Set up OBS', 'Настроить OBS')}
            </button>
          )}
        </div>
      </div>
      {canBroadcast && open && (
        <Dialog title={t('Broadcast · OBS', 'Эфир · OBS')} close={close}>
          <p className="hint">
            {t(
              'You control OBS. Stopping retires the key but keeps your permission. The owner can transfer control in People once the slot is free.',
              'Вы управляете OBS. Остановка аннулирует ключ и сохраняет ваше право. Когда слот свободен, владелец может передать управление в разделе «Участники».'
            )}
          </p>
          <p className="font-semibold text-mocha-teal">
            {status} {timing}
          </p>
          {!streamSessionId ? (
            <div className="space-y-4">
              <p>
                {t(
                  'Select a game or film source in OBS. Check the picture and capture its audio separately. Exclude Corvoicer to avoid echo and duplicate speech.',
                  'В OBS выберите игру или фильм. Проверьте картинку. Захватывайте звук источника отдельно, исключите Corvoicer, чтобы не было эха и повторов речи.'
                )}
              </p>
              <p className="hint">
                {t(
                  'Preparing reserves the room slot. You start streaming manually in OBS.',
                  'Подготовка займёт слот комнаты. Передачу нужно запустить вручную в OBS.'
                )}
              </p>
              <button className="primary" disabled={busy || state === 'LIVE'} onClick={onStartStream}>
                {t('Prepare broadcast', 'Подготовить эфир')}
              </button>
            </div>
          ) : (
            <>
              {!whipInfo && (
                <p className="hint">
                  {t(
                    'The key is unavailable. Stop and prepare the broadcast again for a new key.',
                    'Ключ недоступен. Остановите эфир и подготовьте его заново, чтобы получить новый ключ.'
                  )}
                </p>
              )}
              {whipInfo && (
                <div className="space-y-3">
                  <p>
                    {t(
                      'In OBS open Settings → Stream → WHIP. Paste the URL in Server and the token in Bearer Token. Apply and click Start Streaming in OBS.',
                      'В OBS откройте Настройки → Трансляция → WHIP. Вставьте URL в поле «Сервер», токен в Bearer Token. Примените настройки и нажмите «Начать трансляцию» в OBS.'
                    )}
                  </p>
                  <CopyField key={streamSessionId + '-url'} label="WHIP URL" value={whipInfo.whip_url} />
                  <CopyField
                    key={streamSessionId + '-secret'}
                    secret
                    label="Bearer Token"
                    value={whipInfo.whip_bearer_token}
                  />
                </div>
              )}
              <p className="hint">
                {t('Closing this window keeps the slot reserved.', 'Закрытие окна не освобождает слот.')}
              </p>
              {!playing && (
                <button
                  className="btn"
                  onClick={() => {
                    setPreview(false)
                    useStreamStore.setState({ previewOff: !previewOff })
                    useListening.setState({ streamMuted: true })
                  }}
                >
                  {previewOff
                    ? t('Restore muted preview', 'Вернуть тихий просмотр')
                    : t('Turn off preview', 'Отключить предпросмотр')}
                </button>
              )}
              {(playing || previewOff) && (
                <div className="space-y-2">
                  <button className="btn" onClick={() => setPreview(!preview)}>
                    {preview
                      ? t('End preview', 'Завершить проверку')
                      : t('Check video without sound', 'Проверить видео без звука')}
                  </button>
                  {preview && <Preview video={video} />}
                </div>
              )}
              <div className="flex gap-2 flex-wrap">
                <button
                  className="danger"
                  disabled={busy}
                  onClick={() => {
                    setPreview(false)
                    onStopStream()
                  }}
                >
                  {error === 'stop' || error === 'occupied' || error === 'check'
                    ? t('Retry stop', 'Повторить остановку')
                    : state === 'AWAITING_STREAM'
                      ? t('Cancel preparation', 'Отменить подготовку')
                      : t('Stop broadcast', 'Остановить эфир')}
                </button>
                <button className="btn" disabled={busy} onClick={onCheck}>
                  {t('Check status', 'Проверить состояние')}
                </button>
              </div>
            </>
          )}
          {error && (
            <p role="alert" className="text-mocha-yellow">
              {error === 'occupied'
                ? t('Slot still reserved. You can retry stopping.', 'Слот ещё занят. Можно повторить остановку.')
                : error === 'check'
                  ? t('Status unavailable. Check again.', 'Состояние недоступно. Проверьте ещё раз.')
                  : error === 'start'
                    ? t('Preparation failed. Retry.', 'Ошибка подготовки. Повторите попытку.')
                    : t(
                        'Stop not confirmed. Check status or retry.',
                        'Остановка не подтверждена. Проверьте состояние или повторите попытку.'
                      )}
            </p>
          )}
        </Dialog>
      )}
    </>
  )
}
