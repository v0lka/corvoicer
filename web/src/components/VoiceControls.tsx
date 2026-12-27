import { useListening } from '../stores/listening'
import { useText } from '../stores/preferences'
import { IconButton } from './IconButton'

interface Props {
  micEnabled: boolean
  onToggleMic: () => void
  disabled: boolean
  deaf: boolean
  hold: boolean
  isMutedByOwner: boolean
}

export function VoiceControls({ micEnabled, onToggleMic, disabled, deaf, hold, isMutedByOwner }: Props) {
  const t = useText()
  const blocked = disabled || deaf || hold || isMutedByOwner
  let hint = micEnabled
    ? t('Mute microphone', 'Выключить микрофон')
    : t('Unmute microphone', 'Включить микрофон')
  if (isMutedByOwner) hint = t('Microphone muted by host', 'Микрофон отключён владельцем')
  else if (disabled) hint = t('Microphone unavailable while disconnected', 'Микрофон недоступен без связи')
  else if (deaf) hint = t('Enable voices to use the microphone', 'Включите звук разговора, чтобы говорить')
  else if (hold) hint = t('Microphone in push-to-talk mode', 'Микрофон работает по удержанию')

  return (
    <IconButton
      icon={isMutedByOwner ? 'micLocked' : micEnabled ? 'mic' : 'micOff'}
      className={isMutedByOwner ? 'mic-locked' : 'mic-toggle'}
      label={blocked ? hint : t('Microphone', 'Микрофон')}
      hint={hint}
      aria-pressed={micEnabled}
      shortcut={blocked ? undefined : 'mic'}
      disabled={blocked}
      onClick={onToggleMic}
    />
  )
}

export function DeafenButton() {
  const t = useText()
  const deaf = useListening((s) => s.deaf)
  return (
    <IconButton
      shortcut="deaf"
      icon={deaf ? 'deaf' : 'headphones'}
      label={
        deaf
          ? t('Hear voices again · mic off', 'Вернуть разговор · микрофон выкл.')
          : t('Deafen & mute mic', 'Выключить голоса и микрофон')
      }
      aria-pressed={deaf}
      onClick={() => useListening.setState({ deaf: !deaf })}
    />
  )
}
