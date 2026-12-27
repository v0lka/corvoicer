import { useEffect, useRef, useState } from 'react'
import type { RemoteTrack } from 'livekit-client'

import { IconButton } from './IconButton'
import { followOutput } from '../services/output'
import { useSpeech } from '../services/speech'
import { useStreamStore } from '../stores/streamStore'
import { Team } from './Team'
import { useListening, useProfile, ducking } from '../stores/listening'
import { useParticipantStore } from '../stores/participantStore'
import { useText, savePreferences, usePreferences } from '../stores/preferences'

interface Props {
  phrases: (el: HTMLDivElement | null) => void
  streamTrack: RemoteTrack | null
  streamAudioTrack?: RemoteTrack | null
}

export function VideoPanel({ streamTrack, streamAudioTrack, phrases }: Props) {
  const videoRef = useRef<HTMLDivElement>(null)
  const slider = useRef<HTMLInputElement>(null)
  const audioRef = useRef<HTMLAudioElement | null>(null)
  const t = useText()
  const mix = useListening()
  const levels = useProfile()
  const participants = useParticipantStore((s) => s.participants)
  const speaker = useSpeech((s) => s.speaker)
  const reduced = ducking(mix, levels, participants) || (levels.duck && !!speaker && !mix.streamMuted)
  const volume = levels.stream / 100
  const target = mix.streamMuted ? 0 : volume * (reduced ? 1 - levels.depth / 100 : 1)
  const volumeRef = useRef(target)
  volumeRef.current = target
  const { audioBlocked, hasFrame, paused: isStreamPaused, previewOff } = useStreamStore()
  const [pip, setPip] = useState(false)
  const [pipError, setPipError] = useState(false)
  const [element, setElement] = useState<HTMLVideoElement | null>(null)
  const visible = !mix.playing && !previewOff
  useEffect(() => {
    const sliderEl = slider.current
    if (!sliderEl) return
    function wheel(event: WheelEvent) {
      if (event.ctrlKey || !event.deltaY) return
      event.preventDefault()
      const mode = useListening.getState().mode
      const profile = usePreferences.getState()[mode]
      savePreferences({ [mode]: { ...profile, stream: profile.stream - Math.sign(event.deltaY) * 5 } })
    }
    sliderEl.addEventListener('wheel', wheel, { passive: false })
    return () => sliderEl.removeEventListener('wheel', wheel)
  }, [streamTrack, streamAudioTrack, visible])
  useEffect(() => {
    const host = videoRef.current
    if (!host || !visible || !streamTrack || isStreamPaused) return
    const el = streamTrack.attach() as HTMLVideoElement
    el.muted = true
    el.playsInline = true
    el.className = 'w-full h-full object-contain'
    const ready = () => useStreamStore.setState({ hasFrame: true })
    const waiting = () => useStreamStore.setState({ hasFrame: false })
    const enter = () => setPip(true)
    const leave = () => setPip(false)
    el.addEventListener('playing', ready)
    el.addEventListener('waiting', waiting)
    el.addEventListener('enterpictureinpicture', enter)
    el.addEventListener('leavepictureinpicture', leave)
    host.appendChild(el)
    setElement(el)
    if (el.readyState >= 2) ready()
    return () => {
      if (document.pictureInPictureElement === el) void document.exitPictureInPicture().catch(() => {})
      el.removeEventListener('playing', ready)
      el.removeEventListener('waiting', waiting)
      el.removeEventListener('enterpictureinpicture', enter)
      el.removeEventListener('leavepictureinpicture', leave)
      streamTrack.detach(el)
      el.remove()
      waiting()
      leave()
      setElement(null)
      setPipError(false)
    }
  }, [streamTrack, isStreamPaused, visible])
  async function picture() {
    if (!element) return
    setPipError(false)
    try {
      if (document.pictureInPictureElement === element) await document.exitPictureInPicture()
      else {
        await element.requestPictureInPicture()
        if (!element.isConnected && document.pictureInPictureElement === element)
          await document.exitPictureInPicture()
      }
    } catch {
      setPipError(true)
    }
  }

  useEffect(() => {
    if (!streamAudioTrack || !visible) return
    const el = streamAudioTrack.attach() as HTMLAudioElement
    el.volume = volumeRef.current
    el.muted = useListening.getState().streamMuted || useStreamStore.getState().paused
    el.autoplay = true
    const release = followOutput(el)
    audioRef.current = el
    el.hidden = true
    document.body.appendChild(el)
    el.play().then(
      () => {
        if (audioRef.current === el) useStreamStore.setState({ audioBlocked: false })
      },
      () => {
        if (audioRef.current === el) useStreamStore.setState({ audioBlocked: true })
      }
    )
    return () => {
      release()
      streamAudioTrack.detach(el)
      el.remove()
      audioRef.current = null
      useStreamStore.setState({ audioBlocked: false })
    }
  }, [streamAudioTrack, visible])

  useEffect(() => {
    const el = audioRef.current
    if (!el) return
    el.muted = isStreamPaused || mix.streamMuted
  }, [isStreamPaused, mix.streamMuted, streamAudioTrack])

  // Only speech transitions ramp. Changes to base level never stack attenuation.
  const previous = useRef(false)
  useEffect(() => {
    const el = audioRef.current
    if (!el) return
    const duration = previous.current === reduced || mix.streamMuted || volume === 0 ? 0 : reduced ? 150 : 600
    previous.current = reduced
    const start = performance.now()
    const from = el.volume
    let timer = 0
    const step = () => {
      const fraction = duration ? Math.min(1, (performance.now() - start) / duration) : 1
      el.volume = from + (target - from) * fraction
      if (fraction < 1) timer = window.setTimeout(step, 16)
    }
    step()
    return () => window.clearTimeout(timer)
  }, [target, reduced, streamAudioTrack, mix.streamMuted, volume])

  return (
    <section
      tabIndex={0}
      data-playback
      aria-label={t('Player', 'Плеер')}
      className="flex-1 flex flex-col min-h-0 bg-mocha-crust"
    >
      <div className="flex-1 relative min-h-0">
        {visible && streamTrack && !isStreamPaused && !hasFrame && (
          <div className="absolute inset-0 z-10 bg-mocha-crust">
            <Team playing={false} phrases={phrases} />
          </div>
        )}
        {visible && streamTrack && !isStreamPaused ? (
          <div
            ref={videoRef}
            className="absolute inset-0"
            onDoubleClick={() => document.querySelector<HTMLButtonElement>('[data-fullscreen]')?.click()}
          />
        ) : visible && isStreamPaused ? (
          <div className="absolute inset-0 flex flex-col items-center justify-center gap-3 p-4 text-center">
            <p>
              {t(
                'The broadcast continues. Missed parts cannot be replayed.',
                'Эфир продолжается. Пропущенный фрагмент нельзя перемотать.'
              )}
            </p>
            <button className="primary" onClick={() => useStreamStore.setState({ paused: false })}>
              {t('Return to live', 'Вернуться в эфир')}
            </button>
          </div>
        ) : (
          <Team playing={mix.playing} phrases={phrases} />
        )}
      </div>
      {visible && (streamTrack || streamAudioTrack) && (
        <div data-chrome className="playback-tools flex items-center flex-wrap gap-2 p-2 bg-mocha-crust">
          {!isStreamPaused && (
            <IconButton
              icon="pause"
              label={t('Pause viewing', 'Приостановить просмотр')}
              onClick={() => useStreamStore.setState({ paused: true })}
            />
          )}
          {streamAudioTrack && (
            <>
              <IconButton
                shortcut="mute"
                icon={mix.streamMuted ? 'muted' : 'volume'}
                label={
                  mix.streamMuted
                    ? t('Unmute broadcast', 'Включить звук эфира')
                    : t('Mute broadcast', 'Выключить звук эфира')
                }
                onClick={() => useListening.setState({ streamMuted: !mix.streamMuted })}
              />
              <input
                ref={slider}
                type="range"
                min="0"
                max="100"
                step="5"
                value={levels.stream}
                aria-label={t('Broadcast volume', 'Громкость эфира')}
                onChange={(e) => savePreferences({ [mix.mode]: { ...levels, stream: +e.target.value } })}
              />
              <span className="tabular-nums text-sm">{levels.stream}%</span>
              {audioBlocked && (
                <button
                  className="primary"
                  onClick={() => {
                    useListening.setState({ streamMuted: false })
                    void audioRef.current
                      ?.play()
                      .then(() => useStreamStore.setState({ audioBlocked: false }))
                      .catch(() => {})
                  }}
                >
                  {t('Allow audio', 'Разрешить звук')}
                </button>
              )}
            </>
          )}
          {document.pictureInPictureEnabled &&
            element?.requestPictureInPicture &&
            !element.disablePictureInPicture && (
              <IconButton
                icon="pip"
                label={
                  pip ? t('Return video', 'Вернуть видео') : t('Picture in picture', 'Картинка в картинке')
                }
                aria-pressed={pip}
                onClick={picture}
              />
            )}
          {pipError && <span role="alert">{t('Cannot open video window', 'Не удалось открыть окно видео')}</span>}
        </div>
      )}
    </section>
  )
}
