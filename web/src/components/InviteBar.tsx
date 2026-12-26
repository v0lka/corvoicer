interface InviteBarProps {
  inviteToken: string
  copied: boolean
  copiedLink: boolean
  onCopyInvite: () => void
  onCopyInviteLink: () => void
}

// Sidebar block showing the raw invite token, with copy buttons for the
// token itself and for the shareable invite link.
export function InviteBar({ inviteToken, copied, copiedLink, onCopyInvite, onCopyInviteLink }: InviteBarProps) {
  return (
    <div className="px-3 py-2 border-b border-slate-700/50 space-y-2">
      <div className="flex items-center gap-2">
        <span className="text-xs text-slate-400 shrink-0">Invite:</span>
        <span className="text-xs font-mono text-slate-300 truncate flex-1" title={inviteToken}>
          {inviteToken}
        </span>
        <button
          onClick={onCopyInvite}
          className="px-2 py-0.5 bg-slate-700 hover:bg-slate-600 text-slate-300 text-xs rounded shrink-0"
        >
          {copied ? 'Copied!' : 'Copy'}
        </button>
      </div>
      <button
        onClick={onCopyInviteLink}
        className="w-full px-2 py-0.5 bg-slate-700 hover:bg-slate-600 text-slate-300 text-xs rounded"
        title="Copy a shareable link that fills in the invite token automatically"
      >
        {copiedLink ? 'Copied!' : 'Copy invite link'}
      </button>
    </div>
  )
}
