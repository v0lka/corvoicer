import { useLayoutEffect, useId, useRef, useState, type ReactNode } from 'react'

import { IconButton } from './IconButton'
import { savePreferences, usePreferences, useText } from '../stores/preferences'

export function Dialog({ title, children, close }: { title: string; children: ReactNode; close: () => void }) {
  const ref = useRef<HTMLDialogElement>(null)
  const id = useId()
  const t = useText()
  useLayoutEffect(() => {
    const el = ref.current!
    if (el.showModal) el.showModal()
    else el.open = true
    return () => el.close?.()
  }, [])
  return (
    <dialog ref={ref} aria-labelledby={id} onCancel={close} className="panel space-y-5">
      <div className="flex items-center justify-between gap-4">
        <h2 className="text-xl font-semibold break-words min-w-0" id={id}>
          {title}
        </h2>
        <button className="btn" aria-label={t('Cancel', 'Отмена')} onClick={close}>
          ×
        </button>
      </div>
      {children}
    </dialog>
  )
}

export function Settings({ forget }: { forget?: () => void }) {
  const t = useText()
  const { language, font, rememberedName, autoTheater } = usePreferences()
  const [open, setOpen] = useState(false)
  const title = t('Settings', 'Настройки')
  return (
    <>
      <IconButton icon="settings" label={title} aria-haspopup="dialog" onClick={() => setOpen(true)} />
      {open && (
        <Dialog title={title} close={() => setOpen(false)}>
          <label className="block">
            {t('Language', 'Язык')}
            <select
              className="field"
              value={language}
              onChange={(e) => savePreferences({ language: e.target.value === 'ru' ? 'ru' : 'en' })}
            >
              <option value="ru">Русский</option>
              <option value="en">English</option>
            </select>
          </label>
          <label className="block">
            {t('Chat text size', 'Размер текста чата')} · {font} px
            <input
              type="range"
              className="block w-full"
              min="12"
              max="26"
              value={font}
              onChange={(e) => savePreferences({ font: +e.target.value })}
            />
          </label>
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={autoTheater}
              onChange={(e) => savePreferences({ autoTheater: e.target.checked })}
            />
            {t('Open theater when video starts', 'Открывать кинотеатр при начале видео')}
          </label>
          {rememberedName && (
            <button
              className="btn"
              onClick={() => {
                savePreferences({ rememberedName: '' })
                forget?.()
              }}
            >
              {t('Forget my name', 'Забыть имя')}
            </button>
          )}
          <p className="hint">
            {t(
              'Reset both audio profiles, text size, language and saved name.',
              'Сбросить звук обоих режимов, шрифт, язык и сохранённое имя.'
            )}
          </p>
          <button
            className="btn"
            onClick={() => {
              savePreferences({}, true)
              forget?.()
            }}
          >
            {t('Reset preferences', 'Сбросить настройки')}
          </button>
        </Dialog>
      )}
    </>
  )
}

export function Choice({
  className = 'flex rounded-xl bg-mocha-crust/60 p-1 gap-1',
  label,
  options,
  value,
  change,
}: {
  label: string
  className?: string
  options: [string, string]
  value: boolean
  change: (value: boolean) => void
}) {
  return (
    <div role="group" aria-label={label} className={className}>
      {options.map((option, i) => (
        <button
          key={i}
          type="button"
          className="choice"
          aria-pressed={value === (i === 0)}
          onClick={() => change(i === 0)}
        >
          {option}
        </button>
      ))}
    </div>
  )
}

export function Failure({ code, message = '' }: { code?: string; message?: string }) {
  const t = useText()
  const messages: Record<string, string> = {
    'Connection lost: could not rejoin the room': t(
      'Connection lost. Join again with your invitation.',
      'Соединение потеряно. Войдите заново по приглашению.'
    ),
    ROOM_EXPIRED: t('Room expired. Ask for a new link.', 'Срок комнаты истёк. Попросите новую ссылку.'),
    PARTICIPANT_KICKED: t('You were removed by the owner.', 'Владелец исключил вас из комнаты.'),
    ROOM_FULL: t('The room is full. Try joining again shortly.', 'Нет свободных мест. Повторите вход чуть позже.'),
    ROOM_UNAVAILABLE: t('Room unavailable. Ask for a new link.', 'Комната недоступна. Попросите новую ссылку.'),
    INVALID_TOKEN: t(
      'Invalid or expired invitation. Ask for a new link.',
      'Приглашение недействительно. Попросите новую ссылку.'
    ),
    INVALID_ADMIN_TOKEN: t(
      'Invalid admin token. Cancel and enter a new one.',
      'Неверный ключ. Отмените создание и введите другой.'
    ),
    RATE_LIMITED: t('Too many requests. Wait and retry.', 'Слишком много запросов. Подождите и повторите.'),
    network: t('Check your connection and try again.', 'Проверьте соединение и повторите попытку.'),
    'Leave failed': t(
      'Disconnected locally. Leave was not confirmed. If broadcasting, stop OBS and ask the owner to check the broadcast.',
      'Сервер не подтвердил выход. Если вы вели эфир, остановите OBS и попросите владельца проверить трансляцию.'
    ),
    'Stop failed': t(
      'Could not confirm stream stop. Check OBS.',
      'Сервер не подтвердил остановку эфира. Проверьте OBS.'
    ),
  }
  return (
    <p role="alert" className="text-mocha-red text-sm break-words">
      {messages[code || message] ||
        t(code ? 'Action failed. Please retry.' : message, 'Не удалось выполнить действие. Повторите попытку.')}
    </p>
  )
}
