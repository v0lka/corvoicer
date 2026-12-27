import { useContext, useState } from 'react'

import { useStreamStore } from '../stores/streamStore'
import { useText } from '../stores/preferences'
import { DelegationContext } from '../hooks/useDelegation'
import { Dialog } from './Common'
import { useParticipantStore } from '../stores/participantStore'

interface RoomActionsRowProps {
  isOwner: boolean
  onCloseRoom: () => void
  onLeave: () => void
}

export function RoomActionsRow({ isOwner, onCloseRoom, onLeave }: RoomActionsRowProps) {
  const t = useText()
  const [action, setAction] = useState<'leave' | 'close' | null>(null)
  const { state, streamSessionId } = useStreamStore()
  const count = useParticipantStore((s) => Array.from(s.participants.values()).filter((p) => !p.isLocal).length)
  const { view, wasAssigned } = useContext(DelegationContext)
  const delegated = view ? view.selected || (isOwner && !!view.target_id) : wasAssigned
  const active = delegated || (isOwner && !!streamSessionId)
  const close = t('Close for everyone', 'Закрыть для всех')
  return (
    <>
      <div className="tool-group room-exit" role="group" aria-label={t('Exit options', 'Выход из комнаты')}>
        {isOwner && (
          <button className="btn bg-transparent text-mocha-maroon" onClick={() => setAction('close')}>
            {close}
          </button>
        )}
        <button
          className="btn"
          disabled={(isOwner || view?.selected) && (state === 'PROVISIONING' || state === 'STOPPING')}
          onClick={() => (active ? setAction('leave') : onLeave())}
        >
          {t('Leave', 'Выйти')}
        </button>
      </div>
      {action && (
        <Dialog
          title={
            action === 'close'
              ? close
              : delegated
                ? t('Leave and cancel delegation?', 'Выйти и отменить передачу прав?')
                : t('Leave and stop stream?', 'Выйти и остановить эфир?')
          }
          close={() => setAction(null)}
        >
          {action === 'close' && (
            <p>
              {t('Other people disconnected', 'Будут отключены другие участники')} · {count}
            </p>
          )}
          <p>
            {action === 'close'
              ? t(
                  'Everyone will disconnect. The broadcast and invitation will end.',
                  'Все отключатся. Эфир завершится, приглашение перестанет действовать.'
                )
              : delegated
                ? t(
                    'This cancels the offer or assignment and stops any broadcast. Others can keep talking.',
                    'Предложение или назначение отменится, текущий эфир остановится. Остальные смогут продолжить разговор.'
                  )
                : t(
                    'The broadcast will stop for everyone. Others can stay and talk.',
                    'Эфир завершится для всех. Остальные смогут продолжить разговор.'
                  )}
          </p>
          <button
            className="danger"
            onClick={() => {
              setAction(null)
              if (action === 'close') onCloseRoom()
              else onLeave()
            }}
          >
            {action === 'close'
              ? t('Confirm closure', 'Подтвердить закрытие')
              : delegated
                ? t('Confirm leave', 'Подтвердить выход')
                : t('Stop and leave', 'Остановить и выйти')}
          </button>
        </Dialog>
      )}
    </>
  )
}
