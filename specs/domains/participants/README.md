# Participants

## Purpose

The Participants domain manages participant sessions within a room: who joined, their role (`owner` or `member`), whether they have left, their owner-mute state, and their LiveKit identity. A participant session is the bearer credential used for all post-join actions.

## Key Files

- `server/internal/domain/participant.go` — `ParticipantSession` entity
- `server/internal/service/room.go` — session creation (join), clearing `left_at` (rejoin), setting `left_at` (leave), `MuteParticipant`
- `server/internal/api/handlers/rooms.go` — join / rejoin / leave / mute handlers
- `server/internal/repository/sqlite/participants.go` — participant SQL; atomic capacity-checked join insert (`CreateIfCapacity`) and rejoin reactivation (`ClearLeftAtIfCapacity`)
- `server/internal/livekit/roomservice.go` — LiveKit mute + metadata update
- `web/src/stores/participantStore.ts` — client participant list state
- `web/src/hooks/useLiveKitRoom.ts` — LiveKit participant events, metadata, speaking, sounds

## Core Types

- `domain.ParticipantSession` — `server/internal/domain/participant.go`.
- `Participant` (client list entry) — `web/src/stores/participantStore.ts`.

## Flow

```
Create room -> INSERT participant_sessions(role='owner', left_at=NULL)
Join        -> CreateIfCapacity: one BEGIN IMMEDIATE transaction checks active
               count < maxParticipants, then INSERT participant_sessions(
               role='member', left_at=NULL, muted_by_owner=0), else ErrRoomFull
              -> LiveKit token identity = participant_session_id, name = display_name
Rejoin      -> ClearLeftAtIfCapacity: one BEGIN IMMEDIATE transaction; already
               active -> idempotent success; else active count <
               maxParticipants -> clear left_at, else ErrRoomFull
Leave       -> set left_at = now
```

In the LiveKit room, the client tracks participants from LiveKit events:

- `ParticipantConnected` / `ParticipantDisconnected` -> add/remove non-`stream:` participants in `participantStore`; join/leave sounds for non-`stream:` identities.
- `ActiveSpeakersChanged` -> `updateSpeaking`.
- `ParticipantMetadataChanged` -> parse `{"muted_by_owner": bool}` into the store.
- The ingress participant identity starts with `stream:` and is excluded from voice/join/leave handling and from `participantStore` (it is not shown in the participants list).

Participant list is sorted local-first, then alphabetically by display name.

## Invariants

- `participant_session_id` is the participant's identity in LiveKit and the credential for rejoin, leave, stream and chat calls.
- A participant has exactly one role, `owner` or `member`; only the creator is `owner` — `TestCreateRoomInitialState` (service suite).
- A participant is active while `left_at IS NULL`; room capacity counts only active participants and is enforced atomically with the join insert by `ParticipantRepository.CreateIfCapacity` and with rejoin reactivation by `ParticipantRepository.ClearLeftAtIfCapacity` — `TestJoinRoomRejectsFullRoom`, `TestRejoinRoomRejectsFullRoom` (service suite), `TestCreateIfCapacityConcurrentLimit`, `TestClearLeftAtIfCapacityEnforcesCap`, `TestClearLeftAtIfCapacityConcurrentLimit` (sqlite suite).
- Display names are 1–50 UTF-8 runes, validated at create/join before any service call — `TestCreateRoomDisplayNameLengthCountsRunes`, `TestJoinRoomDisplayNameLengthCountsRunes` (handlers suite).
- `muted_by_owner` is persisted (`participant_sessions.muted_by_owner`, default 0 — `TestMutedByOwnerDefaultsToZero`, sqlite suite) and mirrored into LiveKit participant metadata — `TestMuteMirrorsMetadata` (service suite).
- The `stream:<room_id>` participant is an ingress identity, not a user participant.

## Configuration

| Parameter | Source | Default | Notes |
| --- | --- | --- | --- |
| `RoomMaxParticipants` | constant in `config.Load` | `16` | Cap on active participants per room |
| display name length | validation in handlers | 1–50 UTF-8 runes | Applies to owner and member; counted with `utf8.RuneCountInString` |

The cap is enforced by `TestConfigConstants` (config suite).

## Extension Points

- Add participant attributes via a migration on `participant_sessions` and a matching field on `domain.ParticipantSession`.
- Extend the metadata JSON (`web/src/hooks/useLiveKitRoom.ts` / `RoomService.MuteParticipant`) for new per-participant flags.
- New owner-only actions belong in `RoomService` with an ownership check.

## Related Specs

- [Moderation](moderation.md) — owner mute/unmute controls
- [Rooms](../rooms/README.md) — session creation, leave, rejoin
- [Voice](../voice.md) — microphone state and owner-mute enforcement on the client
- [LiveKit Contract](../../contracts/livekit.md) — identity and metadata conventions
