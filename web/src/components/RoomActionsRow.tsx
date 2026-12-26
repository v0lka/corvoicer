import { Participants } from './Participants'

interface RoomActionsRowProps {
  isOwner: boolean
  onCloseRoom: () => void
  onLeave: () => void
}

// Header row of the room sidebar: the participant list plus the owner's
// close-room action and the leave button.
export function RoomActionsRow({ isOwner, onCloseRoom, onLeave }: RoomActionsRowProps) {
  return (
    <div className="flex items-center justify-between px-3 py-2 border-b border-slate-700/50 gap-2">
      <Participants />
      {isOwner ? (
        <button
          onClick={onCloseRoom}
          className="px-2 py-1 bg-red-600/20 hover:bg-red-600/40 text-red-400 text-xs rounded"
          title="Close the room for everyone and return to the landing screen"
        >
          Close Room
        </button>
      ) : null}
      <button
        onClick={onLeave}
        className="px-2 py-1 bg-red-600/20 hover:bg-red-600/40 text-red-400 text-xs rounded"
      >
        Leave
      </button>
    </div>
  )
}
