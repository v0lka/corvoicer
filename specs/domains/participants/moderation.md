# Moderation (Owner Mute and Kick)

## Role

Lets the room owner restrict a participant's microphone and speech requests and kick a participant out of the room, persisted in the database and enforced through LiveKit room-service calls and participant metadata.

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

An OBS assignment grants no moderation permissions. Removing the selected participant invalidates a pending offer or active assignment and initiates retirement of their Ingress. Muting voice does not change the assignment.

Mute:

`RoomService.MuteParticipant(roomID, requesterSessionID, targetPublicID, mute)`:
check owner, reject self-mute and require an active target in the same room.
If the state matches, retry only the metadata mirror. Otherwise write the DB,
apply the track restriction (rollback on failure), then mirror metadata. Each step is enforced by the
moderation tests in `server/internal/service/room_test.go` (service suite) —
see the Invariants section.

Client enforcement:

- `useLiveKitRoom` mirrors metadata into the participant store. `useVoiceChat` reads the restriction, disables an active microphone and blocks activation. `VoiceControls` shows the localized restriction. Owner mute suppresses speech requests while text remains available.
- The owner can toggle restrictions for other participants. The microphone and removal buttons share a group labeled with the participant’s display name. Hover and focus hints identify the target. `Participants` sends the target public ID and updates the store after a successful response.

Kick:

`RoomService.KickParticipant(roomID, requesterSessionID, targetPublicID)`:

```
room := GetByID(roomID)                      (missing -> ErrRoomNotFound)
requester == room.OwnerSessionID             (else -> ErrNotOwner)
target := GetByPublicID(targetPublicID)       (missing -> ErrParticipantNotFound)
target.ParticipantSessionID != requester     (else -> plain error)
target.RoomID == roomID                      (else -> plain error)
target.LeftAt != nil                         -> idempotent success (return nil)
LiveKit RemoveParticipant(roomID, target.PublicID)    (absent from LiveKit -> nil; error aborts)
participants.Kick(target.ParticipantSessionID)                    (one statement: left_at = now, kicked = 1)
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
- The owner confirms removal in a dialog. `ParticipantDisconnected` removes the target from the live roster. Kicking a broadcaster starts cleanup after the database write. The pending-stop worker covers an unsuccessful retirement.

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
- Repeated requests with the same desired state only update LiveKit metadata — `TestMuteIsIdempotent` (service suite).
- The database is authoritative: on LiveKit mute failure the `muted_by_owner` value is rolled back to its previous value — `TestMuteRollsBackOnLiveKitFailure` (service suite).
- `muted_by_owner` is mirrored into LiveKit participant metadata as `{"muted_by_owner": <bool>}` — `TestMuteMirrorsMetadata` (service suite).
- Restrictions work without a microphone track. A rejoin JWT mirrors the SQLite mute flag. Listeners stop active and queued speech from that identity. Text remains available. Lifting a restriction does not open a microphone. See `TestMuteRetryRepairsMetadata` and `TestMutedRejoinAdvertisesOwnerRestriction`.
- Only the room owner can kick participants — `TestKickRequiresOwner` (service and handlers suites).
- A kick disconnects the target in LiveKit (`RemoveParticipant` with the public_id identity) and marks the session `kicked = 1` with `left_at` set in one statement — `TestKickRemovesParticipantAndMarksKicked` (service suite), `TestKickSetsKickedAndLeftAt` (sqlite suite), `TestKickByOwnerRemovesAndMarksKicked` (handlers suite).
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
