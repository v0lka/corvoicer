export type Translate = (en: string, ru: string) => string
export function elapsed(from: number, now: number) {
  const seconds = Math.max(0, Math.floor((now - from) / 1000))
  return [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
    .map((n) => String(n).padStart(2, '0'))
    .join(':')
}

interface Signal {
  state: string
  playing: boolean
  previewOff: boolean
  paused: boolean
  blocked: boolean
  video: boolean
  frame: boolean
  audio: boolean
}
export function signalLabel(s: Signal, t: Translate) {
  if (s.state === 'STOPPING') return t('Stopping…', 'Останавливаем эфир…')
  if (s.state === 'PROVISIONING') return t('Preparing OBS…', 'Готовим OBS…')
  if (s.state === 'FAILED') return t('Source disconnected', 'Источник отключён')
  if (s.state === 'IDLE') return t('No broadcast', 'Эфира нет')
  if (s.state === 'AWAITING_STREAM') return t('Waiting for OBS', 'Ждём сигнал OBS')
  if (s.playing || s.previewOff)
    return t('Source connected · Preview off', 'Источник подключён · Предпросмотр выключен')
  if (s.paused) return t('Viewing paused', 'Просмотр приостановлен')
  if (s.blocked) return t('Browser blocked audio', 'Браузер заблокировал звук')
  if (s.video && s.frame) return s.audio ? t('On air', 'Эфир идёт') : t('Video without audio', 'Видео без звука')
  if (s.audio) return t('Audio only · Waiting for video', 'Есть звук, ждём видео')
  return t('Waiting for media', 'Получаем видео')
}
