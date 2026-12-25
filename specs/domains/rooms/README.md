# Rooms

## Purpose

The Rooms domain owns the room lifecycle: admin-gated creation, invite-based joining, rejoining after a reload, leaving, and room metadata. A room is the container for participants, one active stream slot and chat history.

## Key Files

- `server/internal/service/room.go` — `RoomService`: CreateRoom, JoinRoom, RejoinRoom, LeaveRoom, GetRoomInfo, MuteParticipant
- `server/internal/service/invite.go` — invite token signing, validation and hashing
- `server/internal/api/handlers/rooms.go` — HTTP handlers for rooms, auth validation, leave, mute, rejoin
- `server/internal/domain/room.go` — `Room` entity
- `server/internal/domain/participant.go` — `ParticipantSession` entity
- `server/internal/domain/errors.go` — sentinel errors (`ErrRoomNotFound`, `ErrRoomClosed`, `ErrRoomExpired`, `ErrRoomFull`, `ErrInvalidInviteToken`, `ErrNotOwner`)
- `server/internal/repository/sqlite/rooms.go` — room SQL; active participant count; expiry deletion
- `server/internal/repository/sqlite/participants.go` — participant session SQL; atomic capacity-checked join insert (`CreateIfCapacity`) and rejoin reactivation (`ClearLeftAtIfCapacity`)
- `server/internal/config/config.go` — `RoomDefaultTTL`, `RoomMaxParticipants`
- `web/src/hooks/useSessionActions.ts` — create / join / leave orchestration; `web/src/hooks/useSessionRestore.ts` — session restore
- `web/src/components/LandingScreen.tsx` — create / join / admin screen and create/join error display
- `web/src/stores/roomStore.ts` — client room state and localStorage session
- `web/src/services/api.ts` — `validateAdminToken`, `createRoom`, `joinRoom`, `rejoinRoom`, `leaveRoom`

## Core Types

- `domain.Room` — `server/internal/domain/room.go`.
- `service.RoomInfo` — the `GET /api/v1/rooms/{room_id}` payload (`server/internal/service/room.go`).
- `RoomState` — the client room state union in `web/src/types/index.ts`.

## Flow

```
Create (admin-gated):
  validateAdminToken(admin_token) ──► {valid:true}
  CreateRoom(owner_display_name, admin_token)
    -> roomId=uuid v4, ownerSessionId=uuid v4, expiresAt=now+TTL
    -> inviteToken = HMAC token (see invite-tokens.md), inviteTokenHash = SHA-256
    -> INSERT rooms(open), INSERT participant_sessions(role=owner)
    <- {room_id, invite_token, invite_url, owner_session_id, livekit_token, livekit_url}

Join (invite):
  JoinRoom(invite_token, display_name)
    -> validate HMAC + expiry -> roomId
    -> room must be status 'open' and now < expires_at
    -> CreateIfCapacity(participant, maxParticipants): one BEGIN IMMEDIATE
       transaction, active participants (left_at IS NULL) < maxParticipants
       -> INSERT participant_sessions(role=member), else ErrRoomFull
    <- {room_id, participant_session_id, livekit_token, livekit_url, role,
        muted_by_owner, active_stream?}

Rejoin (page reload / session restore):
  RejoinRoom(participant_session_id)
    -> participant exists; room 'open' and not expired
    -> ClearLeftAtIfCapacity(participant, maxParticipants): one BEGIN IMMEDIATE
       transaction; already active -> idempotent success; else active count
       (left_at IS NULL) < maxParticipants -> clear left_at, else ErrRoomFull
    <- {..., display_name, muted_by_owner, active_stream? (only if broadcaster)}

Leave:
  LeaveRoom(participant_session_id)
    -> set left_at = now
    -> if leaver is active broadcaster: delete ingress, end stream, clear active stream
    <- {left:true}
```

Client room state machine (`web/src/stores/roomStore.ts`, driven by `web/src/hooks/useSessionActions.ts` / `web/src/hooks/useSessionRestore.ts` / `web/src/hooks/useLiveKitRoom.ts`):

```
NOT_CONNECTED --join/create/rejoin--> CONNECTING --joined--> CONNECTED
CONNECTING --failure--> NOT_CONNECTED
CONNECTED --explicit leave--> NOT_CONNECTED
```

Transient LiveKit connection loss does not change `state`: `useLiveKitRoom` toggles the separate `reconnecting` flag (`RoomEvent.Reconnecting` → `true`, `RoomEvent.Reconnected` → `false`, shown as "Reconnecting..." in the status bar), and `RoomEvent.Disconnected` clears tracks/participants and the LiveKit `Room` reference while `state` stays `CONNECTED`. The `DISCONNECTED` value remains part of the `RoomState` type and status-bar colors but is not currently entered.

The client persists `{roomId, participantId, inviteToken, role, whipInfo, streamSessionId}` in `localStorage` under `corvoicer_session`; on mount it calls `rejoinRoom(participantId)` and restores connection state.

Explicit leave (`web/src/hooks/useSessionActions.ts`, `handleLeave`): when the user is the owner and a stream is `LIVE`/`AWAITING_STREAM`, the client sets the stream state to `STOPPING` and calls `api.stopStream` before `api.leaveRoom`; viewers never call `stopStream`. Afterwards `resetRoom()`/`resetChat()`/`resetStream()` clear the stores and LiveKit params.

## Invariants

- A room's `room_id` is a UUID v4 generated at creation; the LiveKit room name equals it.
- A newly created room has `status = 'open'`, `active_stream_session_id = NULL`, and `expires_at = created_at + ROOM_DEFAULT_TTL`; the creator is recorded as the `owner` participant — enforced by `TestCreateRoomInitialState` (service suite).
- All invite joiners are `member`.
- A room is joinable and rejoignable only while `status = 'open'` and `now < expires_at` — enforced by `TestJoinRoomRejectsClosedRoom`, `TestJoinRoomRejectsExpiredRoom` and `TestRejoinRoomRejectsClosedAndExpired` (service suite).
- Active participant count is `COUNT(*) WHERE room_id=? AND left_at IS NULL`; a room accepts at most 16 active participants, and the count check plus the insert/reactivation are atomic: `ParticipantRepository.CreateIfCapacity` (join) and `ParticipantRepository.ClearLeftAtIfCapacity` (rejoin) each run one `BEGIN IMMEDIATE` transaction, so concurrent joins and rejoins never exceed the cap — enforced by `TestJoinRoomRejectsFullRoom`, `TestRejoinRoomRejectsFullRoom` (service suite), `TestCreateIfCapacityConcurrentLimit`, `TestCreateIfCapacityEnforcesSixteen`, `TestClearLeftAtIfCapacityEnforcesCap`, `TestClearLeftAtIfCapacityConcurrentLimit` (sqlite suite), and the cap by `TestConfigConstants` (config suite).
- Only the SHA-256 hash of the invite token is stored; the raw token is returned once at creation — enforced by `TestHashTokenIsSHA256OfToken` (service suite).
- `GET /api/v1/rooms/{room_id}` exposes room metadata without authentication.
- Leaving marks `left_at`; rejoining clears it only when the room has a free active slot (an already-active rejoin is idempotent, a full room returns `ErrRoomFull`); both are idempotent with respect to the room's active stream slot — enforced by `TestRejoinRoomRejectsFullRoom`, `TestRejoinRoomReactivatesBelowCapacity` and `TestRejoinRoomIsIdempotentWhenAlreadyActiveAtCap` (service suite).
- When the leaving participant is the active broadcaster, leaving also deletes the ingress and frees the stream slot — enforced by `TestLeaveByBroadcasterEndsStreamAndClearsSlot` (service suite).

## Configuration

| Parameter | Source | Default | Notes |
| --- | --- | --- | --- |
| `ROOM_DEFAULT_TTL` | env (Go duration) | `24h` | Applied at creation; also embedded in the invite token expiry |
| `RoomMaxParticipants` | constant in `config.Load` | `16` | Active participant cap; mirrored by `deploy/config/livekit.yaml` `room.max_participants` |
| `ADMIN_TOKEN` | env (required, >= 8 chars) | — | Gates room creation |
| `INVITE_TOKEN_SECRET` | env (required, >= 32 bytes) | — | Signs invite tokens |

Defaults and the required-secret rules are enforced by `TestLoadDefaults`, `TestLoadRejectsShortAdminToken` and `TestLoadRejectsShortInviteSecret` (config suite); the constant cap by `TestConfigConstants` (config suite).

## Extension Points

- Add room metadata by extending `domain.Room` and the `rooms` table via a new migration (never edit an applied migration).
- Add a new role by extending the `role` CHECK constraint in a migration and the role handling in `RoomService`.
- New lifecycle actions belong in `RoomService`; expose them through a handler in `server/internal/api/handlers/rooms.go`.

## Related Specs

- [Invite Tokens](invite-tokens.md) — token format and validation rules
- [Participants](../participants/README.md) — participant session lifecycle
- [Streaming](../streaming/README.md) — who may start a stream and slot ownership
- [HTTP API](../../contracts/http-api.md) — room endpoints and error codes
- [Persistence](../../contracts/persistence.md) — rooms and participant_sessions schema
- [ADR-004](../../decisions/004-hmac-invite-tokens.md) — why signed stateless invites
