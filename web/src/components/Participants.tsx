import { useCallback, useContext, useState } from 'react'

import { useParticipantStore } from '../stores/participantStore'
import { useRoomStore } from '../stores/roomStore'
import { Avatar, MicState, usePeople } from './Team'
import { DelegationContext } from '../hooks/useDelegation'
import { OfferBroadcast } from './Delegation'
import { Dialog } from './Common'
import { IconButton } from './IconButton'
import { useText } from '../stores/preferences'
import { api } from '../services/api'
import { logger } from '../utils/logger'

export function Participants() {
  const { view } = useContext(DelegationContext)
  const t = useText()
  const [failed, setFailed] = useState(false)
  const [kick, setKick] = useState<string>()
  const roomState = useRoomStore((s) => s.state)
  const roomId = useRoomStore((s) => s.roomId)
  const participantId = useRoomStore((s) => s.participantId)
  const role = useRoomStore((s) => s.role)
  const participants = Array.from(usePeople().values())
  const target = participants.find((p) => p.identity === kick)
  const setMutedByOwner = useParticipantStore((s) => s.setMutedByOwner)

  const isOwner = role === 'owner'

  const handleMuteToggle = useCallback(
    async (targetPublicId: string, currentMuteState: boolean) => {
      if (!roomId || !participantId) return

      const newMuteState = !currentMuteState
      setFailed(false)
      try {
        await api.muteParticipant(roomId, targetPublicId, newMuteState, participantId)
        // Optimistically update the local store
        setMutedByOwner(targetPublicId, newMuteState)
      } catch (err) {
        setFailed(true)
        logger.error('Failed to toggle mute:', err)
      }
    },
    [roomId, participantId, setMutedByOwner]
  )

  const handleKick = useCallback(
    async (targetPublicId: string) => {
      if (!roomId || !participantId) return

      setFailed(false)
      try {
        await api.kickParticipant(roomId, targetPublicId, participantId)
        // LiveKit disconnects the kicked participant; the resulting
        // ParticipantDisconnected event removes them from the store.
      } catch (err) {
        setFailed(true)
        logger.error('Failed to kick participant:', err)
      }
    },
    [roomId, participantId]
  )

  if (roomState !== 'CONNECTED') {
    return (
      <div className="flex-1">
        <span className="text-xs font-medium text-mocha-subtext0 uppercase tracking-wider">
          {t('Participants', 'Участники')}
        </span>
        <p className="text-mocha-overlay2 text-xs mt-1">{t('Not in a room', 'Вы вне комнаты')}</p>
      </div>
    )
  }

  // Sort: local first, then alphabetical
  const sorted = [...participants].sort((a, b) => {
    if (a.isLocal && !b.isLocal) return -1
    if (!a.isLocal && b.isLocal) return 1
    return a.displayName.localeCompare(b.displayName)
  })

  return (
    <div className="flex-1">
      <span className="text-xs font-medium text-mocha-subtext0 uppercase tracking-wider">
        {t('Participants', 'Участники')} ({participants.length})
      </span>
      {isOwner && view?.can_broadcast && view.occupied && (
        <p className="hint">
          {t(
            'Stop the broadcast before offering it to someone else.',
            'Для передачи прав сначала остановите эфир.'
          )}
        </p>
      )}
      <ul className="mt-1 divide-y divide-mocha-surface0/60">
        {sorted.map((p) => (
          <li key={p.identity} className="flex items-center gap-1.5 py-2 text-sm">
            <Avatar person={p} compact />
            <div className="flex-1 min-w-0">
              <p className="break-words">
                {p.displayName}
                {p.isLocal && t(' (You)', ' (Вы)')}
              </p>
              <p className="text-xs">
                <MicState person={p} />
              </p>
              {view?.target_id === p.identity && (
                <p className="text-mocha-teal">
                  {view.state === 'pending'
                    ? t('Offer pending', 'Ждём ответа')
                    : t('Broadcaster', 'Ведущий эфира')}
                </p>
              )}
            </div>
            {isOwner && !p.isLocal && (
              <div
                role="group"
                aria-label={t('Participant actions', 'Действия с участником') + ' · ' + p.displayName}
                className="tool-group participant-actions shrink-0"
              >
                <OfferBroadcast id={p.identity} name={p.displayName} />
                <IconButton
                  icon={p.isMutedByOwner ? 'mic' : 'micOff'}
                  className={p.isMutedByOwner ? 'text-mocha-yellow' : ''}
                  label={
                    (p.isMutedByOwner
                      ? t('Allow voice and speech', 'Разрешить голос и озвучку')
                      : t('Mute voice and speech', 'Отключить голос и озвучку')) +
                    ' · ' +
                    p.displayName
                  }
                  onClick={() => handleMuteToggle(p.identity, p.isMutedByOwner)}
                />
                <IconButton
                  icon="removePerson"
                  className="remove-person"
                  label={t('Kick participant ', 'Исключить участника ') + p.displayName}
                  aria-haspopup="dialog"
                  onClick={() => setKick(p.identity)}
                />
              </div>
            )}
          </li>
        ))}
      </ul>
      {failed && (
        <p role="alert" className="text-mocha-red">
          {t('Action failed. Try again.', 'Действие не выполнено. Повторите попытку.')}
        </p>
      )}
      {target && (
        <Dialog
          title={t('Remove ', 'Исключить ') + target.displayName + '?'}
          close={() => setKick(undefined)}
        >
          <p>
            {t(
              'Their session will end and cannot reconnect.',
              'Сеанс участника завершится без автоматического возврата.'
            )}
          </p>
          {view?.target_id === target.identity && (
            <p>
              {t(
                'This also cancels the offer or stops their broadcast.',
                'Предложение отменится, текущий эфир участника остановится.'
              )}
            </p>
          )}
          <button
            className="danger"
            onClick={() => {
              setKick(undefined)
              handleKick(target.identity)
            }}
          >
            {t('Confirm removal', 'Исключить')}
          </button>
        </Dialog>
      )}
    </div>
  )
}
