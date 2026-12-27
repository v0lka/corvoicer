import { useEffect, useState } from 'react'
import { Track, type Room, type RemoteTrack } from 'livekit-client'

import { IconButton } from './IconButton'
import { useRoomStore } from '../stores/roomStore'
import { useStreamStore } from '../stores/streamStore'
import { useListening } from '../stores/listening'
import { useText } from '../stores/preferences'
import { REJOIN_MAX_ATTEMPTS } from '../hooks/useSessionActions'
import { measure, metrics, diagnosticReport, type Counter, type Measurement } from '../utils/diagnostics'
import { Dialog } from './Common'
import { STREAM_IDENTITY_PREFIX } from '../types'

interface Props {
  video: RemoteTrack | null
  audio: RemoteTrack | null
  room: Room | null
}

function Diagnostics({ video, audio, room, close }: Props & { close: () => void }) {
  const t = useText()
  const { liveConnected, reconnecting } = useRoomStore()
  const { state, audioBlocked, error } = useStreamStore()
  const [sample, setSample] = useState<Measurement>(() => ({ time: Date.now() }))
  const [report, setReport] = useState('')
  const [copied, setCopied] = useState<'manual' | 'ok'>()
  const [failed, setFailed] = useState(false)
  useEffect(() => {
    let stopped = false
    let timer: number
    let previous: Counter | undefined
    let last: RemoteTrack | undefined
    const refresh = async () => {
      const track =
        video ??
        audio ??
        Array.from(room?.remoteParticipants.values() ?? [])
          .find(
            (p) =>
              !p.identity.startsWith(STREAM_IDENTITY_PREFIX) && p.getTrackPublication(Track.Source.Microphone)?.track
          )
          ?.getTrackPublication(Track.Source.Microphone)?.track
      try {
        const snapshot = measure(await track?.getRTCStatsReport(), last === track ? previous : undefined)
        if (stopped) return
        last = track
        previous = snapshot.counter
        setSample(snapshot.sample)
        setFailed(false)
      } catch {
        if (stopped) return
        setSample({ time: Date.now() })
        setFailed(true)
      }
      timer = window.setTimeout(refresh, 1000)
    }
    void refresh()
    return () => {
      stopped = true
      clearTimeout(timer)
    }
  }, [video, audio, room])
  const category =
    !liveConnected || reconnecting
      ? 'offline'
      : audioBlocked
        ? 'audio_blocked'
        : error === 'start'
          ? 'no_media'
          : state === 'FAILED'
            ? 'source_lost'
            : failed
              ? 'stats_unavailable'
              : !video && !audio
                ? 'no_media'
                : 'none'
  const labels = {
    rttMs: t('Server round trip, ms', 'До сервера и обратно, мс'),
    lossPercent: t('Packet loss, %', 'Потери пакетов, %'),
    width: t('Width, px', 'Ширина, px'),
    height: t('Height, px', 'Высота, px'),
    fps: t('Frames per second', 'Кадров в секунду'),
    kbps: t('Incoming video, kbit/s', 'Входящее видео, кбит/с'),
    dropped: t('Dropped frames', 'Пропущено кадров'),
  }
  return (
    <Dialog title={t('Connection details', 'Диагностика связи')} close={close}>
      <p className="hint">
        {t(
          'Round trip to the media server does not measure delay relative to other viewers. Only available tracks are sampled.',
          'Время до медиасервера и обратно не показывает отставание от других зрителей. Данные доступны только для получаемых дорожек.'
        )}
      </p>
      <dl>
        {metrics.map((key) => (
          <div key={key} className="flex justify-between gap-2 border-b border-mocha-surface0 py-1">
            <dt>{labels[key]}</dt>
            <dd className="text-mocha-teal tabular-nums">{sample[key] ?? t('No data', 'Нет данных')}</dd>
          </div>
        ))}
      </dl>
      <p className="hint">
        {t('Local only. Nothing is sent.', 'Только на этом устройстве. Данные никуда не отправляются.')}
      </p>
      {report ? (
        <>
          <textarea
            readOnly
            aria-label={t('Report preview', 'Предпросмотр отчёта')}
            rows={11}
            className="field font-mono text-sm"
            value={report}
            onFocus={(e) => e.target.select()}
          />
          <button
            className="primary"
            onClick={async () => {
              try {
                await navigator.clipboard.writeText(report)
                setCopied('ok')
              } catch {
                setCopied('manual')
              }
            }}
          >
            {t('Copy report', 'Скопировать отчёт')}
          </button>
          <p role="status">
            {copied === 'ok'
              ? t('Copied', 'Скопировано')
              : copied === 'manual'
                ? t('Select and copy the report manually.', 'Выделите и скопируйте отчёт вручную.')
                : null}
          </p>
        </>
      ) : (
        <button className="btn" onClick={() => setReport(diagnosticReport(sample, category))}>
          {t('Copy diagnostics…', 'Скопировать диагностику…')}
        </button>
      )}
    </Dialog>
  )
}

export function StatusBar(props: Props) {
  const { liveConnected, reconnecting } = useRoomStore()
  const attempt = useListening((s) => s.attempt)
  const error = useStreamStore((s) => s.error)
  const t = useText()
  const [open, setOpen] = useState(false)
  return (
    <>
      {liveConnected && !reconnecting && !attempt ? (
        <IconButton
          icon="signal"
          label={t('Connected · Connection details', 'Подключено · Диагностика связи')}
          className="text-mocha-teal"
          aria-haspopup="dialog"
          onClick={() => setOpen(true)}
        />
      ) : (
        <button
          className="btn"
          title={t('Connection details', 'Диагностика связи')}
          onClick={() => setOpen(true)}
        >
          {attempt
            ? t('Rejoining', 'Повторный вход') + ' · ' + attempt + '/' + REJOIN_MAX_ATTEMPTS
            : reconnecting
              ? t('Reconnecting...', 'Восстанавливаем соединение…')
              : t('Connecting…', 'Подключение…')}
        </button>
      )}
      {open && <Diagnostics {...props} close={() => setOpen(false)} />}
      {error && error !== 'occupied' && (
        <span role="alert" className="text-mocha-red">
          {t('Check broadcast controls.', 'Проверьте управление эфиром.')}
        </span>
      )}
    </>
  )
}
