interface Props {
  displayName: string
  setDisplayName: (value: string) => void
  inviteToken: string
  setInviteToken: (value: string) => void
  showJoin: boolean
  setShowJoin: (value: boolean) => void
  adminToken: string
  setAdminToken: (value: string) => void
  adminUnlocked: boolean
  showAdminInput: boolean
  setShowAdminInput: (value: boolean) => void
  adminError: string
  sessionError: string
  notice: string
  isRestoringSession: boolean
  createRoom: () => void
  joinRoom: () => void
  unlockAdmin: () => void
}

export function LandingScreen({
  displayName,
  setDisplayName,
  inviteToken,
  setInviteToken,
  showJoin,
  setShowJoin,
  adminToken,
  setAdminToken,
  adminUnlocked,
  showAdminInput,
  setShowAdminInput,
  adminError,
  sessionError,
  notice,
  isRestoringSession,
  createRoom,
  joinRoom,
  unlockAdmin,
}: Props) {
  return (
    <div className="flex h-screen bg-[#1b2636] text-slate-200 items-center justify-center">
      <div className="w-80 space-y-4">
        <h1 className="text-2xl font-bold text-center mb-6">Corvoicer</h1>
        {isRestoringSession ? (
          <div className="text-center py-4">
            <div className="inline-block animate-spin rounded-full h-6 w-6 border-2 border-slate-600 border-t-blue-500 mb-2"></div>
            <p className="text-slate-400 text-sm">Restoring session...</p>
          </div>
        ) : (
          <>
            <input
              type="text"
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
              placeholder="Your display name"
              className="w-full bg-slate-800 border border-slate-600 rounded px-3 py-2 text-sm text-slate-200 placeholder-slate-500 focus:outline-none focus:border-slate-400"
            />
            {adminUnlocked ? (
              <button
                onClick={createRoom}
                disabled={!displayName.trim()}
                className="w-full py-2 bg-blue-600 hover:bg-blue-700 text-white rounded font-medium disabled:opacity-50 disabled:cursor-not-allowed"
              >
                Create Room
              </button>
            ) : !showAdminInput ? (
              <button
                onClick={() => setShowAdminInput(true)}
                className="w-full py-2 bg-slate-700 hover:bg-slate-600 text-slate-300 rounded font-medium text-sm"
              >
                I have an admin token
              </button>
            ) : (
              <div className="space-y-2">
                <input
                  type="password"
                  value={adminToken}
                  onChange={(e) => setAdminToken(e.target.value)}
                  placeholder="Enter admin token"
                  className={`w-full bg-slate-800 border rounded px-3 py-2 text-sm text-slate-200 placeholder-slate-500 focus:outline-none focus:border-slate-400 ${adminError ? 'border-red-500' : 'border-slate-600'}`}
                />
                {adminError && <p className="text-red-400 text-xs">{adminError}</p>}
                <button
                  onClick={unlockAdmin}
                  disabled={!adminToken.trim()}
                  className="w-full py-2 bg-blue-600 hover:bg-blue-700 text-white rounded font-medium text-sm disabled:opacity-50 disabled:cursor-not-allowed"
                >
                  Unlock
                </button>
              </div>
            )}
            <div className="text-center text-slate-500 text-sm">or</div>
            {!showJoin ? (
              <button
                onClick={() => setShowJoin(true)}
                className="w-full py-2 bg-slate-700 hover:bg-slate-600 text-slate-200 rounded font-medium"
              >
                Join with Invite
              </button>
            ) : (
              <div className="space-y-2">
                <input
                  type="text"
                  value={inviteToken}
                  onChange={(e) => setInviteToken(e.target.value)}
                  placeholder="Paste invite token"
                  className="w-full bg-slate-800 border border-slate-600 rounded px-3 py-2 text-sm text-slate-200 placeholder-slate-500 focus:outline-none focus:border-slate-400"
                />
                <button
                  onClick={joinRoom}
                  disabled={!inviteToken.trim() || !displayName.trim()}
                  className="w-full py-2 bg-green-600 hover:bg-green-700 text-white rounded font-medium disabled:opacity-50 disabled:cursor-not-allowed"
                >
                  Join Room
                </button>
              </div>
            )}
            {notice && (
              <p role="status" className="text-amber-400 text-xs text-center break-words">{notice}</p>
            )}
            {sessionError && (
              <p role="alert" className="text-red-400 text-xs text-center break-words">{sessionError}</p>
            )}
          </>
        )}
      </div>
    </div>
  )
}
