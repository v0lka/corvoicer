import { useState } from 'react'

import { IconButton } from './IconButton'
import { allowedKeys, savePreferences, usePreferences, useText, type Command } from '../stores/preferences'
import { Dialog } from './Common'
import type { useShortcuts } from '../hooks/useShortcuts'

type Controls = ReturnType<typeof useShortcuts>

function keyName(key: string, off: string) {
  return key.replace('Key', '').replace('ArrowUp', '↑').replace('ArrowDown', '↓') || off
}

export function HoldToTalk({ controls: c, disabled }: { controls: Controls; disabled: boolean }) {
  const t = useText()
  const key = usePreferences((s) => s.keys.ptt)
  if (!c.hold) return null
  return (
    <button
      className="primary select-none touch-none"
      disabled={disabled}
      onPointerDown={(e) => {
        if (e.button === 0) {
          e.currentTarget.setPointerCapture(e.pointerId)
          c.press()
        }
      }}
      onPointerUp={c.release}
      onLostPointerCapture={c.release}
      onPointerCancel={c.release}
      onKeyDown={(e) => {
        if (!e.repeat && !e.ctrlKey && !e.altKey && !e.metaKey && (e.key === ' ' || e.key === 'Enter')) {
          e.preventDefault()
          c.press()
        }
      }}
      onKeyUp={(e) => {
        if (e.key === ' ' || e.key === 'Enter') c.release()
      }}
      onBlur={c.release}
      onContextMenu={(e) => e.preventDefault()}
    >
      {c.pressed ? t('Release to mute', 'Отпустите для тишины') : t('Hold to talk', 'Удерживать для речи')} ·{' '}
      {keyName(key, t('Off', 'Выкл.'))}
    </button>
  )
}

export function Shortcuts({ controls: c }: { controls: Controls }) {
  const t = useText()
  const keys = usePreferences((s) => s.keys)
  const [collision, setCollision] = useState(false)
  const labels: Record<Command, string> = {
    mic: t('Toggle microphone', 'Микрофон'),
    deaf: t('Deafen', 'Не слышать разговор'),
    ptt: t('Hold to talk', 'Удерживать для речи'),
    chat: t('Focus chat', 'Перейти в чат'),
    fullscreen: t('Fullscreen', 'На весь экран'),
    theater: t('Theater', 'Кинотеатр'),
    mute: t('Player · mute', 'Плеер · звук'),
    up: t('Player · louder', 'Плеер · громче'),
    down: t('Player · quieter', 'Плеер · тише'),
    help: t('Shortcuts', 'Клавиши'),
  }
  return (
    <>
      <IconButton
        icon="keyboard"
        shortcut="help"
        label={labels.help}
        aria-haspopup="dialog"
        onClick={() => c.setHelp(true)}
      />
      {c.help && (
        <Dialog title={labels.help} close={() => c.setHelp(false)}>
          <label className="block">
            <input type="checkbox" checked={c.hold} onChange={(e) => c.changeMode(e.target.checked)} />{' '}
            {t('Push to talk', 'Передача по удержанию')}
          </label>
          <p className="hint">
            {t(
              'Shortcuts work in the focused tab outside input fields. For a game in another window use an open microphone or a headset button. Player keys require focus on the player.',
              'Клавиши действуют в активной вкладке вне полей ввода. Для игры в другом окне используйте открытый микрофон или кнопку гарнитуры. Команды плеера требуют фокуса на нём.'
            )}
          </p>
          <div className="space-y-2">
            {(Object.keys(keys) as Command[]).map((command) => (
              <label className="flex items-center justify-between gap-2" key={command}>
                {labels[command]}
                <select
                  className="rounded-lg p-2 bg-mocha-surface0"
                  value={keys[command]}
                  onChange={(e) => {
                    const code = e.target.value
                    if (code && Object.values(keys).includes(code)) {
                      setCollision(true)
                      return
                    }
                    setCollision(false)
                    savePreferences({ keys: { ...keys, [command]: code } })
                  }}
                >
                  {allowedKeys
                    .filter(
                      (code) =>
                        !code || code.startsWith('Key') || code === '?' || command === 'up' || command === 'down'
                    )
                    .map((code) => (
                      <option key={code} value={code}>
                        {keyName(code, t('Off', 'Выкл.'))}
                      </option>
                    ))}
                </select>
              </label>
            ))}
          </div>
          {collision && (
            <p role="alert" className="text-mocha-yellow">
              {t(
                'Already assigned. Turn the other command off first.',
                'Клавиша занята. Сначала отключите другую команду.'
              )}
            </p>
          )}
          <p className="hint">
            {t(
              'Esc closes the dialog. Enter sends text, Ctrl/⌘ + Enter requests speech. Speak my messages swaps them. Shift + Enter starts a new line.',
              'Esc закрывает диалог. Enter отправляет текст, Ctrl/⌘ + Enter запрашивает озвучку. «Озвучивать мои реплики» меняет действия местами. Shift + Enter переносит строку.'
            )}
          </p>
        </Dialog>
      )}
    </>
  )
}
