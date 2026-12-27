import { useEffect, useState } from 'react'

import type { AudioDevice } from '../hooks/useAudioDevices'
import { IconButton } from './IconButton'
import { useListening } from '../stores/listening'
import { useText } from '../stores/preferences'
import { canSelectOutput, checkOutput, chooseOutput, testOutput, useOutput } from '../services/output'
import { Dialog } from './Common'
import { SpeechSettings } from './SpeechControls'

interface Props {
  micEnabled: boolean
  disabled: boolean
  noiseSuppression: boolean
  echoCancellation: boolean
  onNoiseSuppressionChange: (enabled: boolean) => void
  onEchoCancellationChange: (enabled: boolean) => void
  inputDevices: AudioDevice[]
  deviceId: string
  onDeviceChange: (id: string) => void
  devicesLoading: boolean
}

function MicrophoneTest({ deviceId, micEnabled }: Pick<Props, 'deviceId' | 'micEnabled'>) {
  const t = useText()
  const [active, setActive] = useState(false)
  const [level, setLevel] = useState(0)
  const [error, setError] = useState('')
  useEffect(() => {
    if (!active) return
    let ended = false,
      stream: MediaStream | undefined,
      ctx: AudioContext | undefined,
      frame = 0
    const stop = () => {
      ended = true
      cancelAnimationFrame(frame)
      stream?.getTracks().forEach((track) => track.stop())
      void ctx?.close()
    }
    async function start() {
      try {
        const captured = await navigator.mediaDevices.getUserMedia({
          audio: deviceId ? { deviceId: { exact: deviceId } } : true,
        })
        if (ended) {
          captured.getTracks().forEach((track) => track.stop())
          return
        }
        stream = captured
        ctx = new AudioContext()
        const analyser = ctx.createAnalyser()
        ctx.createMediaStreamSource(stream).connect(analyser)
        const values = new Uint8Array(analyser.fftSize)
        const update = () => {
          analyser.getByteTimeDomainData(values)
          const peak = values.reduce((n, x) => Math.max(n, Math.abs(x - 128)), 0)
          setLevel(Math.min(100, peak * 2))
          frame = requestAnimationFrame(update)
        }
        update()
      } catch (err) {
        if (!ended) {
          setError(err instanceof DOMException ? err.name : 'failed')
          setActive(false)
        }
      }
    }
    void start()
    return stop
  }, [active, deviceId])
  return (
    <div className="space-y-2">
      <p className="hint">
        {micEnabled
          ? t(
              'The test is local. Others can still hear you.',
              'Проверка локальная. В комнате вас по-прежнему слышно.'
            )
          : t(
              'Only you see the level. No audio is sent to the room.',
              'Уровень видите только вы. Звук в комнату не передаётся.'
            )}
      </p>
      <button
        className="btn"
        onClick={() => {
          setActive(!active)
          setLevel(0)
          setError('')
        }}
      >
        {active ? t('Stop test', 'Остановить проверку') : t('Test microphone', 'Проверить микрофон')}
      </button>
      {active && (
        <meter
          className="w-full"
          aria-label={t('Microphone level', 'Уровень микрофона')}
          max={100}
          value={level}
        />
      )}
      {error && (
        <p role="alert" className="text-mocha-maroon">
          {error === 'NotAllowedError'
            ? t('Allow microphone access in browser settings.', 'Разрешите микрофон в настройках браузера.')
            : error === 'NotFoundError' || error === 'OverconstrainedError'
              ? t('Connect a microphone.', 'Подключите микрофон.')
              : t('Microphone unavailable. Retry the test.', 'Микрофон недоступен. Повторите проверку.')}
        </p>
      )}
    </div>
  )
}

function MicrophoneSettings({
  micEnabled,
  disabled,
  noiseSuppression,
  echoCancellation,
  onNoiseSuppressionChange,
  onEchoCancellationChange,
  inputDevices,
  deviceId,
  onDeviceChange,
  devicesLoading,
}: Props) {
  const t = useText()
  const inputs = inputDevices.filter((d) => d.deviceId)
  const selected = inputs.find((d) => d.deviceId === deviceId)
  const placeholder = deviceId
    ? t('Select a microphone', 'Выберите микрофон')
    : t('System microphone', 'Системный микрофон')
  return (
    <div className="space-y-3 pb-5 border-b border-mocha-surface0">
      <label className="block">
        {t('Microphone', 'Микрофон')}
        <select
          className="field truncate disabled:cursor-not-allowed"
          value={selected?.deviceId ?? ''}
          disabled={disabled || devicesLoading || inputs.length === 0 || (!!selected && inputs.length === 1)}
          onChange={(e) => onDeviceChange(e.target.value)}
        >
          {!selected && (
            <option value="" disabled>
              {devicesLoading ? t('Loading…', 'Загрузка…') : placeholder}
            </option>
          )}
          {inputs.map((d) => (
            <option key={d.deviceId} value={d.deviceId}>
              {d.label.replace(/^Microphone /, t('Microphone ', 'Микрофон '))}
            </option>
          ))}
        </select>
      </label>
      <fieldset
        disabled={disabled || micEnabled}
        className="flex flex-wrap gap-x-4 gap-y-2 text-sm disabled:opacity-60"
      >
        <label className="flex items-center gap-2">
          <input
            type="checkbox"
            checked={noiseSuppression}
            onChange={(e) => onNoiseSuppressionChange(e.target.checked)}
          />
          {t('Noise suppression', 'Шумоподавление')}
        </label>
        <label className="flex items-center gap-2">
          <input
            type="checkbox"
            checked={echoCancellation}
            onChange={(e) => onEchoCancellationChange(e.target.checked)}
          />
          {t('Echo cancellation', 'Эхоподавление')}
        </label>
      </fieldset>
      <p className="hint">
        {micEnabled
          ? t(
              'Mute the microphone to change audio processing.',
              'Выключите микрофон, чтобы изменить обработку звука.'
            )
          : t(
              'Noise and echo reduction depend on your browser and microphone. Some devices require reconnecting.',
              'Подавление шума и эха зависит от браузера и микрофона. Иногда требуется переподключение.'
            )}
      </p>
      <MicrophoneTest deviceId={deviceId} micEnabled={micEnabled} />
    </div>
  )
}

export function AudioSettings(props: Props) {
  const t = useText()
  const stream = useListening((s) => s.mode === 'stream')
  const [page, setPage] = useState<'audio' | 'speech' | null>(null)
  const [devices, setDevices] = useState<MediaDeviceInfo[]>([])
  const { device, warning } = useOutput()
  useEffect(() => {
    const media = navigator.mediaDevices
    if (!media?.enumerateDevices) return
    let stale = false
    const refresh = async () => {
      try {
        const outputs = (await media.enumerateDevices()).filter((d) => d.kind === 'audiooutput' && d.deviceId)
        if (!stale) {
          setDevices(outputs)
          checkOutput(outputs)
        }
      } catch {
        if (!stale) useOutput.setState({ warning: 'denied' })
      }
    }
    void refresh()
    media.addEventListener('devicechange', refresh)
    return () => {
      stale = true
      media.removeEventListener('devicechange', refresh)
    }
  }, [page])
  const label = t('Audio', 'Звук')
  const speech = t('Speech', 'Озвучка')
  const problem = warning && (
    <p role="alert" className="text-mocha-yellow text-sm">
      {warning === 'lost'
        ? t('Output disconnected. Check system output.', 'Устройство отключено. Проверьте системный выход.')
        : warning === 'denied'
          ? t('Cannot switch output. Check permissions.', 'Не удалось сменить выход. Проверьте разрешения.')
          : t('Playback blocked. Retry the sound test.', 'Браузер заблокировал звук. Повторите тест.')}
    </p>
  )
  return (
    <>
      <IconButton icon="audio" label={label} aria-haspopup="dialog" onClick={() => setPage('audio')} />
      {stream && (
        <IconButton icon="speech" label={speech} aria-haspopup="dialog" onClick={() => setPage('speech')} />
      )}
      {!page && problem}
      {page && (
        <Dialog title={page === 'audio' ? label : speech} close={() => setPage(null)}>
          {page === 'speech' ? (
            <SpeechSettings />
          ) : (
            <>
              <MicrophoneSettings {...props} />
              <label className="block">
                {t('Media output', 'Выход голосов и эфира')}
                <select
                  className="field"
                  disabled={!canSelectOutput()}
                  value={device}
                  onChange={(e) => void chooseOutput(e.target.value)}
                >
                  <option value="">{t('System output', 'Системный выход')}</option>
                  {devices.map((d, i) => (
                    <option key={d.deviceId} value={d.deviceId}>
                      {d.label || t('Output ', 'Выход ') + (i + 1)}
                    </option>
                  ))}
                </select>
              </label>
              {!canSelectOutput() && (
                <p className="hint">
                  {t(
                    'This browser uses system output only.',
                    'В этом браузере доступен только системный выход.'
                  )}
                </p>
              )}
              {canSelectOutput() && !devices.length && (
                <p className="hint">
                  {t(
                    'No other outputs available. Check device permissions.',
                    'Другие выходы недоступны. Проверьте разрешения браузера.'
                  )}
                </p>
              )}
              <div className="flex flex-wrap gap-2">
                <button className="btn" onClick={() => void testOutput()}>
                  {t('Test sound', 'Проверить звук')}
                </button>
                <button className="btn" onClick={() => setPage('speech')}>
                  {speech}
                </button>
              </div>
              {problem}
            </>
          )}
        </Dialog>
      )}
    </>
  )
}
