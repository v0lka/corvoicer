# Moderation (Owner Mute)

## Role

Lets the room owner mute or unmute a participant's microphone, persisted in the database and enforced through LiveKit track muting and participant metadata.

## Key Files

- `server/internal/service/room.go` — `MuteParticipant`
- `server/internal/api/handlers/rooms.go` — `MuteParticipant` handler
- `server/internal/livekit/roomservice.go` — `MuteParticipantTrack`, `UpdateParticipantMetadata`
- `server/internal/repository/sqlite/participants.go` — `SetMutedByOwner`
- `web/src/components/Participants.tsx` — owner mute toggle buttons
- `web/src/hooks/useVoiceChat.ts` — forces mic off, blocks unmute
- `web/src/hooks/useLiveKitRoom.ts` — reads/updates `muted_by_owner` from metadata
- `web/src/hooks/useAudioDevices.ts` — microphone device state

## Behavior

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

## Error Handling

| Condition | Server result | HTTP |
| --- | --- | --- |
| Requester is not the room owner | `domain.ErrNotOwner` | `403 NOT_OWNER` |
| Room not found | `domain.ErrRoomNotFound` | `404 ROOM_NOT_FOUND` |
| Target participant not found | `domain.ErrParticipantNotFound` | `404 PARTICIPANT_NOT_FOUND` |
| Owner mutes self / target in another room / target left | plain error (non-sentinel) | `500 MUTE_FAILED` |
| LiveKit mute fails | DB rolled back, error returned | `500 MUTE_FAILED` |
| LiveKit metadata update fails | error returned (DB already updated) | `500 MUTE_FAILED` |

## Invariants

- Only the room owner can mute or unmute participants — `TestMuteRequiresOwner` (service suite).
- Self-mute requests from the owner are rejected — `TestMuteRejectsSelf` (service suite).
- The target must belong to the same room and be active (`left_at IS NULL`) — `TestMuteRejectsTargetInOtherRoom`, `TestMuteRejectsInactiveTarget` (service suite).
- Repeated requests with the same desired state return success without calling LiveKit — `TestMuteIsIdempotent` (service suite).
- The database is authoritative: on LiveKit mute failure the `muted_by_owner` value is rolled back to its previous value — `TestMuteRollsBackOnLiveKitFailure` (service suite).
- `muted_by_owner` is mirrored into LiveKit participant metadata as `{"muted_by_owner": <bool>}` — `TestMuteMirrorsMetadata` (service suite).
- An owner-muted participant remains muted from the client until the owner unmutes them.

## Related Specs

- [Participants](README.md) — session model and roles
- [Voice](../voice.md) — microphone state machine on the client
- [LiveKit Contract](../../contracts/livekit.md) — track muting and metadata
- [HTTP API](../../contracts/http-api.md) — mute endpoint
