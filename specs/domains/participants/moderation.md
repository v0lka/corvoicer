# Moderation (Owner Mute and Kick)

## Role

Lets the room owner mute or unmute a participant's microphone and kick a participant out of the room, persisted in the database and enforced through LiveKit room-service calls and participant metadata.

## Key Files

- `server/internal/service/room.go` — `MuteParticipant`, `KickParticipant`
- `server/internal/api/handlers/rooms.go` — `MuteParticipant`, `KickParticipant` handlers
- `server/internal/livekit/roomservice.go` — `MuteParticipantTrack`, `UpdateParticipantMetadata`, `RemoveParticipant`
- `server/internal/repository/sqlite/participants.go` — `SetMutedByOwner`, `Kick`, `ClearLeftAtIfCapacity`
- `server/internal/domain/participant.go` — `ParticipantSession` (`muted_by_owner`, `kicked`, `left_at`)
- `server/internal/domain/errors.go` — `ErrNotOwner`, `ErrParticipantNotFound`, `ErrParticipantKicked`
- `web/src/components/Participants.tsx` — owner mute toggle and kick buttons
- `web/src/services/api.ts` — `muteParticipant`, `kickParticipant`
- `web/src/hooks/useVoiceChat.ts` — forces mic off, blocks unmute
- `web/src/hooks/useLiveKitRoom.ts` — reads/updates `muted_by_owner` from metadata; `onRemoved` on `PARTICIPANT_REMOVED`
- `web/src/hooks/useSessionActions.ts` — `handleRemoved`: removal reset and the diagnostic-rejoin refinement of the landing notice (`REMOVED_*` notices)
- `web/src/hooks/useAudioDevices.ts` — microphone device state

## Behavior

Mute:

`RoomService.MuteParticipant(roomID, requesterSessionID, targetSessionID, mute)`:
owner check, no self-mute, target in the same room and active, idempotent
short-circuit when the state already matches, then DB write, LiveKit track
mute (rollback on failure), and metadata mirror. Each step is enforced by the
moderation tests in `server/internal/service/room_test.go` (service suite) —
see the Invariants section.

Client enforcement:

- `useVoiceChat` reads `muted_by_owner` from the participant store and from `RoomEvent.ParticipantMetadataChanged`; when true it calls `setMicrophoneEnabled(false)` and blocks `toggleMic` while muted.
- `VoiceControls` disables the mic button and shows "Muted by host" plus a 🔇 indicator.
- `Participants` shows a yellow dot with an X for owner-muted participants; the owner sees a mute/unmute button for non-local participants only and updates the store optimistically after the API call.

Kick:

`RoomService.KickParticipant(roomID, requesterSessionID, targetSessionID)`:

```
room := GetByID(roomID)                      (missing -> ErrRoomNotFound)
requester == room.OwnerSessionID             (else -> ErrNotOwner)
target != requester                          (else -> plain error)
target := GetByID(targetSessionID)           (missing -> ErrParticipantNotFound)
target.RoomID == roomID                      (else -> plain error)
target.LeftAt != nil                         -> idempotent success (return nil)
LiveKit RemoveParticipant(roomID, target)    (absent from LiveKit -> nil; error aborts)
participants.Kick(target)                    (one statement: left_at = now, kicked = 1)
```

The LiveKit disconnect runs before the DB write: a LiveKit failure returns the
error and leaves the target active (the kick can be retried), while a target
LiveKit no longer knows about is a success (`RemoveParticipant` lists the room
first and returns nil when the identity is absent). `ParticipantRepository.Kick`
marks the session kicked and left in a single `UPDATE` statement, so the row
leaves the active set (`left_at IS NOT NULL`) and is permanently barred from
rejoining (`kicked = 1`).

Re-entry rule for a kicked session:

- Rejoin is rejected: `RoomService.RejoinRoom` returns `domain.ErrParticipantKicked`
  for a session with `kicked = 1` (and `ClearLeftAtIfCapacity` refuses to
  reactivate it), surfaced as `403 PARTICIPANT_KICKED`.
- The only way back is a fresh join with the same invite token, which creates a
  new participant session; the kicked session stays kicked and left.
- On the kicked client, LiveKit delivers `Disconnected` with reason
  `PARTICIPANT_REMOVED`, handled by `onRemoved`/`handleRemoved` (the room
  removal flow) — the client resets to the landing screen. The reason alone
  cannot distinguish a kick from a room close (both arrive as
  `PARTICIPANT_REMOVED`), so `handleRemoved` shows the neutral notice
  ("You have been disconnected from the room") immediately and refines it
  with a one-shot diagnostic `POST /api/v1/rooms/rejoin`: `403
  PARTICIPANT_KICKED` -> "You have been removed from the room by the owner",
  `410 ROOM_UNAVAILABLE` -> "The room was closed by the owner", `410
  ROOM_EXPIRED` / `404` -> "The room is no longer available", and any other
  answer keeps the neutral notice. The probe never auto-rejoins.
- In the owner's participant list the kicked member disappears through the
  LiveKit `ParticipantDisconnected` event. `Participants` shows a kick button
  (X-user icon) next to the mute button for non-local participants, owner
  only, hidden until hover, mirroring the mute button.

## Error Handling

| Condition | Server result | HTTP |
| --- | --- | --- |
| Requester is not the room owner | `domain.ErrNotOwner` | `403 NOT_OWNER` |
| Room not found | `domain.ErrRoomNotFound` | `404 ROOM_NOT_FOUND` |
| Target participant not found | `domain.ErrParticipantNotFound` | `404 PARTICIPANT_NOT_FOUND` |
| Owner mutes self / target in another room / target left | plain error (non-sentinel) | `500 MUTE_FAILED` |
| LiveKit mute fails | DB rolled back, error returned | `500 MUTE_FAILED` |
| LiveKit metadata update fails | error returned (DB already updated) | `500 MUTE_FAILED` |
| Owner kicks self / target in another room | plain error (non-sentinel) | `500 KICK_FAILED` |
| Kick: target already left (repeat kick) | idempotent success, no LiveKit call, no write | `200 {"kicked":true}` |
| Kick: target missing from LiveKit | treated as success | `200 {"kicked":true}` |
| Kick: LiveKit `RemoveParticipant` fails | error returned, no DB write | `500 KICK_FAILED` |

## Invariants

- Only the room owner can mute or unmute participants — `TestMuteRequiresOwner` (service suite).
- Self-mute requests from the owner are rejected — `TestMuteRejectsSelf` (service suite).
- The target must belong to the same room and be active (`left_at IS NULL`) — `TestMuteRejectsTargetInOtherRoom`, `TestMuteRejectsInactiveTarget` (service suite).
- Repeated requests with the same desired state return success without calling LiveKit — `TestMuteIsIdempotent` (service suite).
- The database is authoritative: on LiveKit mute failure the `muted_by_owner` value is rolled back to its previous value — `TestMuteRollsBackOnLiveKitFailure` (service suite).
- `muted_by_owner` is mirrored into LiveKit participant metadata as `{"muted_by_owner": <bool>}` — `TestMuteMirrorsMetadata` (service suite).
- An owner-muted participant remains muted from the client until the owner unmutes them.
- Only the room owner can kick participants — `TestKickRequiresOwner` (service and handlers suites).
- A kick disconnects the target in LiveKit (`RemoveParticipant` with the participant_session_id identity) and marks the session `kicked = 1` with `left_at` set in one statement — `TestKickRemovesParticipantAndMarksKicked` (service suite), `TestKickSetsKickedAndLeftAt` (sqlite suite), `TestKickByOwnerRemovesAndMarksKicked` (handlers suite).
- Effective kick errors are mapped like mute: non-sentinel failures (owner kicking self, target in another room, LiveKit failure) become `500 KICK_FAILED` — `TestKickRejectsSelf`, `TestKickRejectsTargetInOtherRoom` (service suite), `TestKickSelfReturns500`, `TestKickTargetInOtherRoomReturns500` (handlers suite).
- A kick is idempotent: an already-left target (including a repeat kick) answers success without repeating LiveKit or DB work — `TestKickIsIdempotentWhenTargetAlreadyLeft`, `TestKickIsIdempotentOnRepeat` (service suite), `TestKickIsIdempotent` (handlers suite).
- A target absent from the LiveKit room does not break a kick — the adapter returns nil for a missing participant (`RoomServiceClient.RemoveParticipant`), so the DB mark still runs.
- A kicked session can never rejoin: `RejoinRoom` returns `ErrParticipantKicked` (`403 PARTICIPANT_KICKED`) and `ClearLeftAtIfCapacity` never reactivates `kicked = 1` — `TestRejoinRoomRejectsKickedSession` (service suite), `TestRejoinKickedReturns403` (handlers suite), `TestClearLeftAtIfCapacityRejectsKicked` (sqlite suite).
- Re-entry after a kick requires a fresh join with the invite token, which creates a new participant session — `TestJoinRoomAfterKickCreatesNewSession` (service suite), `TestJoinAfterKickCreatesNewSession` (handlers suite).
- The kick notice on the kicked client is refined by a one-shot diagnostic rejoin (issued once, never retried, never auto-rejoining): `PARTICIPANT_KICKED` surfaces "You have been removed from the room by the owner", and a probe resolving after the user already re-joined leaves the new session's screen untouched — pinned by `web/src/hooks/__tests__/useSessionActions.test.tsx` (`handleRemoved`) (web suite).
- The `kicked` column defaults to 0, so a normal leave (`SetLeftAt`) is never mistaken for a kick — `TestKickedDefaultsToZero`, `TestSetLeftAtDoesNotKick` (sqlite suite).

## Related Specs

- [Participants](README.md) — session model and roles
- [Voice](../voice.md) — microphone state machine on the client
- [LiveKit Contract](../../contracts/livekit.md) — track muting, metadata and participant removal
- [HTTP API](../../contracts/http-api.md) — mute and kick endpoints
