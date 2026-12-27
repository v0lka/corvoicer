import { useContext, useEffect, useState } from 'react'

import { DelegationContext } from '../hooks/useDelegation'
import { useText } from '../stores/preferences'
import { useRoomStore } from '../stores/roomStore'
import { Dialog } from './Common'
import { IconButton } from './IconButton'
import { usePeople } from './Team'

export function OfferBroadcast({ id, name }: { id: string; name: string }) {
  const t = useText()
  const { view, busy, change } = useContext(DelegationContext)
  // Confirmation is keyed to the target member, not to broadcast_version: an
  // unrelated version bump must not close the dialog, while leaving the owner
  // state does.
  const offerable = view?.state === 'owner' && !!view.can_broadcast
  const [confirm, setConfirm] = useState(false)
  useEffect(() => {
    if (!offerable) setConfirm(false)
  }, [offerable])
  if (!view || view.state !== 'owner' || !view.can_broadcast) return null
  return (
    <>
      <IconButton
        icon="broadcast"
        className="text-mocha-teal"
        disabled={busy || view.occupied}
        label={t('Offer broadcast to ', 'Передать эфир · ') + name}
        hint={view.occupied ? t('Stop the broadcast first', 'Сначала остановите эфир') : undefined}
        aria-haspopup="dialog"
        onClick={() => setConfirm(true)}
      />
      {confirm && !view.occupied && (
        <Dialog
          title={t('Offer broadcast to ', 'Передать эфир · ') + name + '?'}
          close={() => setConfirm(false)}
        >
          <p>
            {t(
              'No one can start while you wait. If they accept, only they can start and stop OBS. You keep control of the room and film and can revoke access at any time.',
              'До ответа никто не сможет начать эфир. После принятия только этот участник сможет запускать и останавливать OBS. Вы продолжите управлять комнатой и фильмом и сможете отозвать право в любой момент.'
            )}
          </p>
          <button
            className="primary"
            onClick={() => {
              setConfirm(false)
              change('offer', id)
            }}
          >
            {t('Send offer', 'Предложить')}
          </button>
        </Dialog>
      )}
    </>
  )
}

export function Delegation() {
  const t = useText()
  const { view, busy, failed, change } = useContext(DelegationContext)
  const owner = useRoomStore((s) => s.role === 'owner')
  const people = usePeople()
  const [confirm, setConfirm] = useState(false)
  // Keep the confirmation across an unrelated broadcast_version bump; close it
  // only when the assignment itself (state or target) changes.
  const assignment = `${view?.state ?? ''}:${view?.target_id ?? ''}`
  useEffect(() => {
    setConfirm(false)
  }, [assignment])
  if (!view)
    return (
      <span className="hint" role="status">
        {failed ? (
          <>
            {t('Could not verify broadcast rights.', 'Не удалось проверить права на эфир.')}{' '}
            <button className="btn" onClick={() => change('sync')}>
              {t('Retry', 'Повторить')}
            </button>
          </>
        ) : (
          t('Checking broadcast rights…', 'Проверяем права на эфир…')
        )}
      </span>
    )
  const name = people.get(view.target_id)?.displayName || view.target_name
  const pending = view.state === 'pending'
  const assigned = pending || view.state === 'accepted'
  const label =
    view.state === 'owner'
      ? owner
        ? t('You control OBS', 'Вы управляете OBS')
        : t('The owner controls OBS', 'OBS у владельца')
      : view.state === 'revoking'
        ? t(
            'Retiring the old key. Please wait before starting again.',
            'Аннулируем старый ключ. Новый запуск пока недоступен.'
          )
        : pending
          ? view.selected
            ? t('The owner offers you the broadcast', 'Владелец предлагает вам вести эфир')
            : t('Waiting for a reply · ', 'Ждём ответа · ') + name
          : view.selected
            ? t('You control OBS', 'Вы управляете OBS')
            : t('Broadcaster · ', 'Эфир ведёт · ') + name
  return (
    <div className="flex flex-wrap gap-2 items-center min-w-0 text-sm">
      <span className="min-w-0 break-words text-mocha-subtext1" role="status">
        {label}
      </span>
      {failed && (
        <span className="hint" role="status">
          {t('Showing the last verified rights.', 'Показаны последние подтверждённые права.')}{' '}
          <button className="btn" onClick={() => change('sync')}>
            {t('Retry', 'Повторить')}
          </button>
        </span>
      )}
      {pending && view.selected && (
        <>
          <p className="hint">
            {t(
              'Only you will control OBS. The owner can revoke access. Leaving ends your broadcast.',
              'Только вы сможете управлять OBS. Владелец сможет отозвать право. При выходе эфир остановится.'
            )}
          </p>
          <button className="primary" disabled={busy} onClick={() => change('accept')}>
            {t('Accept broadcast', 'Принять эфир')}
          </button>
          <button className="btn" disabled={busy} onClick={() => change('decline')}>
            {t('Decline', 'Отказаться')}
          </button>
        </>
      )}
      {owner && assigned && (
        <>
          <button
            className="btn"
            disabled={busy}
            onClick={() => (pending ? change('revoke') : setConfirm(true))}
          >
            {pending ? t('Cancel offer', 'Отменить предложение') : t('Revoke access', 'Отозвать право')}
          </button>
          {!pending && confirm && (
            <Dialog
              title={t('Revoke access · ', 'Отозвать право · ') + name + '?'}
              close={() => setConfirm(false)}
            >
              <p>
                {t(
                  'Any broadcast will stop for everyone. The old OBS key will expire. Voice chat stays connected.',
                  'Текущий эфир остановится у всех. Прежний ключ OBS перестанет действовать. Голосовой чат продолжит работать.'
                )}
              </p>
              <button
                className="danger"
                onClick={() => {
                  setConfirm(false)
                  change('revoke')
                }}
              >
                {t('Revoke and stop', 'Отозвать и остановить')}
              </button>
            </Dialog>
          )}
        </>
      )}
    </div>
  )
}
