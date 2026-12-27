import { useState } from 'react'

import { IconButton } from './IconButton'
import { useListening } from '../stores/listening'
import { useText } from '../stores/preferences'
import { buildInviteLink } from '../utils/inviteLink'
import { Dialog } from './Common'

interface InviteBarProps {
  inviteToken: string
  copied: boolean
  copiedLink: boolean
  copyFailed?: boolean
  onCopyInvite: () => void
  onCopyInviteLink: () => void
}

export function InviteBar({
  inviteToken,
  copied,
  copiedLink,
  copyFailed,
  onCopyInvite,
  onCopyInviteLink,
}: InviteBarProps) {
  const [open, setOpen] = useState(false)
  const t = useText()
  const expires = useListening((s) => s.expires)
  const title = t('Guest invitation', 'Приглашение для гостей')
  const link = buildInviteLink(inviteToken, location.origin, location.pathname)
  const success = copiedLink && !copyFailed
  const copiedLabel = t('Link copied', 'Ссылка скопирована')
  return (
    <div className="tool-group room-invite" role="group" aria-label={t('Invitations', 'Приглашения')}>
      <IconButton
        icon={success ? 'check' : 'link'}
        label={t('Invite', 'Пригласить')}
        hint={success ? copiedLabel : t('Copy invite link', 'Скопировать ссылку приглашения')}
        className={success ? 'invite-copied' : 'invite-link'}
        onClick={onCopyInviteLink}
      />
      <span className="sr-only" role="status">
        {success ? copiedLabel : ''}
      </span>
      <IconButton icon="more" label={title} aria-haspopup="dialog" onClick={() => setOpen(true)} />
      {copyFailed && !open && (
        <span role="alert">
          <span className="sr-only">{t('Copy failed.', 'Не удалось скопировать.')}</span>
          <button className="btn text-mocha-yellow" onClick={() => setOpen(true)}>
            {t('Copy manually', 'Скопировать вручную')}
          </button>
        </span>
      )}
      {open && (
        <Dialog title={title} close={() => setOpen(false)}>
          {expires && (
            <p>
              {t('Valid until', 'Действует до')} {new Date(expires).toLocaleString(t('en', 'ru'))}
            </p>
          )}
          <label className="block">
            {t('Invite link', 'Ссылка для входа')}
            <input className="field" readOnly value={link} onFocus={(e) => e.currentTarget.select()} />
          </label>
          <label className="block">
            {t('Invite code', 'Код приглашения')}
            <input className="field" readOnly value={inviteToken} onFocus={(e) => e.currentTarget.select()} />
          </label>
          <button className="btn" onClick={onCopyInvite}>
            {copied ? t('Copied', 'Скопировано') : t('Copy code', 'Скопировать код')}
          </button>
          {copyFailed && (
            <p role="alert">{t('Select and copy the field manually.', 'Выделите и скопируйте поле вручную.')}</p>
          )}
        </Dialog>
      )}
    </div>
  )
}
