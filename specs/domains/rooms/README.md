# Rooms

## Purpose

The Rooms domain owns the room lifecycle: admin-gated creation, invite-based joining, rejoining after a reload, leaving, and room metadata. A room is the container for participants, one active stream slot and chat history.

## Key Files

- `server/internal/service/room.go` — `RoomService`: CreateRoom, JoinRoom, RejoinRoom, LeaveRoom, CloseRoom, ReconcileClosedRooms, GetRoomInfo, MuteParticipant, KickParticipant
- `server/internal/service/invite.go` — invite token signing, validation and hashing
- `server/internal/api/handlers/rooms.go` — HTTP handlers for rooms, auth validation, leave, close, mute, kick, rejoin
- `server/internal/domain/room.go` — `Room` entity
- `server/internal/domain/participant.go` — `ParticipantSession` entity
- `server/internal/domain/errors.go` — sentinel errors (`ErrRoomNotFound`, `ErrRoomClosed`, `ErrRoomExpired`, `ErrRoomFull`, `ErrInvalidInviteToken`, `ErrNotOwner`, `ErrParticipantKicked`)
- `server/internal/repository/sqlite/rooms.go` — room SQL; active participant count; status flip (`SetStatus`); expiry deletion
- `server/internal/repository/sqlite/participants.go` — participant session SQL; atomic capacity-checked join insert (`CreateIfCapacity`), rejoin reactivation (`ClearLeftAtIfCapacity`), `Kick`
- `server/internal/config/config.go` — `RoomDefaultTTL`, `RoomMaxParticipants`
- `web/src/hooks/useSessionActions.ts` — create / join / leave / close / removed-session orchestration; auto-rejoin (`handleAutoRejoin`: `rejoinRoom` with bounded retries and terminal-error landing reset); invite-link prefill (`?token=` / `#token=`) on mount; `web/src/hooks/useSessionRestore.ts` — session restore
- `web/src/hooks/useLiveKitRoom.ts` — LiveKit `Room` lifecycle; `Disconnected(reason)` routing to `onRemoved` (server-side removal) or `onUnrecoverableDisconnect` (auto-rejoin)
- `web/src/components/LandingScreen.tsx` — create / join / admin screen and create/join error display, room-closed notice
- `web/src/utils/inviteLink.ts` — invite-link parsing (`parseInviteTokenFromLocation`: `?token=` then `#token=`, with `history.replaceState` cleanup) and link building (`buildInviteLink`)
- `web/src/App.tsx` — room layout; sidebar invite block (raw token, "Copy" and "Copy invite link", creator only)
- `web/src/stores/roomStore.ts` — client room state, localStorage session and the `liveConnected` transport mirror
- `web/src/services/api.ts` — `validateAdminToken`, `createRoom`, `joinRoom`, `rejoinRoom`, `leaveRoom`, `closeRoom`, `muteParticipant`, `kickParticipant`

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

Join by invite link (SPA, before calling JoinRoom):
  user opens /?token=<raw> or /#token=<raw>
    parseInviteTokenFromLocation(): ?token= first, then #token=
    -> history.replaceState strips the token parameter (other query params kept)
    -> landing: inviteToken prefilled, showJoin = true
    -> manual paste still works and can replace the prefilled token
  creator sidebar: "Copy invite link" copies ${origin}${pathname}?token=<url-encoded raw>
    (buildInviteLink uses URLSearchParams; the raw token stays displayed)

Rejoin (page reload / session restore / auto-rejoin):
  RejoinRoom(participant_session_id)
    -> participant exists; kicked = 1 -> ErrParticipantKicked (re-entry needs a
       fresh join with the invite token, which creates a new session)
    -> room 'open' and not expired
    -> ClearLeftAtIfCapacity(participant, maxParticipants): one BEGIN IMMEDIATE
       transaction; already active -> idempotent success; else active count
       (left_at IS NULL) < maxParticipants -> clear left_at, else ErrRoomFull
    <- {..., display_name, muted_by_owner, active_stream? (only if broadcaster)}

  SPA auto-rejoin after an unrecoverable LiveKit disconnect (no page reload):
    handleAutoRejoin -> RejoinRoom(participantId) -> new LiveKitParams -> reconnect
    one attempt = rejoin call + connect + wait for the room store's
      liveConnected flag (up to 10s): a failed or timed-out connect burns
      the attempt
    retryable failures: up to 3 attempts, backoff 1s / 2s / 4s
    terminal 400/403/404/409/410 or attempts exhausted -> landing + message

Leave:
  LeaveRoom(participant_session_id)
    -> set left_at = now
    -> if leaver is active broadcaster: delete ingress, end stream, clear active stream
    <- {left:true}

Close (owner only, idempotent):
  CloseRoom(room_id, participant_session_id)
    -> room exists (else ErrRoomNotFound), requester == owner_session_id
       (else ErrNotOwner)
    -> already status 'closed' -> {closed:true} without further effects
    -> SetStatus(room_id, 'closed')                     (authoritative commit)
    -> if room has an active stream: StreamEnder.EndActiveStream
       (failures logged, close continues)
    -> for each active participant (owner included):
         LiveKit RemoveParticipant (failures logged, close continues)
         set left_at = now
    <- {closed:true}

Close reconciliation (background, cmd/server/main.go ticker, the same
5-minute cadence as the cleanup runner):
  ReconcileClosedRooms()
    -> for each room with status 'closed' and not yet expired
       (RoomRepository.ListClosedNotExpired):
         for each session still active (left_at IS NULL):
           LiveKit RemoveParticipant (failures logged, pass continues)
           set left_at = now (failures logged, pass continues)
    -> idempotent: a fully processed closed room has no active sessions left

Kick (owner only):
  KickParticipant(room_id, requester, target)
    -> room exists (else ErrRoomNotFound), requester == owner_session_id
       (else ErrNotOwner)
    -> target in the same room and active; already left -> idempotent success
    -> LiveKit RemoveParticipant (absent -> nil) then repo Kick:
       left_at = now, kicked = 1 in one statement
    <- {kicked:true}
```

Client room state machine (`web/src/stores/roomStore.ts`, driven by `web/src/hooks/useSessionActions.ts` / `web/src/hooks/useSessionRestore.ts` / `web/src/hooks/useLiveKitRoom.ts`):

```
NOT_CONNECTED --join/create/rejoin--> CONNECTING --joined--> CONNECTED
CONNECTING --failure--> NOT_CONNECTED
CONNECTED --explicit leave--> NOT_CONNECTED
CONNECTED --server-side removal (owner closed the room / kick)--> NOT_CONNECTED
CONNECTED --unrecoverable LiveKit disconnect--> CONNECTED (auto-rejoin: rejoinRoom -> new lkParams -> reconnect, <= 3 attempts, backoff 1s/2s/4s)
CONNECTED --auto-rejoin terminal error (400/403/404/409/410) or attempts exhausted--> NOT_CONNECTED (landing + message)
```

Transient LiveKit connection loss does not change `state`: `useLiveKitRoom` toggles the separate `reconnecting` flag (`RoomEvent.Reconnecting` → `true`, `RoomEvent.Reconnected` → `false`, shown as "Reconnecting..." in the status bar) and mirrors the actual transport state in the `liveConnected` flag (true once `room.connect` resolves, false on any disconnect or connect failure — the auto-rejoin loop waits on it), and `RoomEvent.Disconnected` clears tracks/participants and the LiveKit `Room` reference while `state` stays `CONNECTED`. The `DISCONNECTED` value remains part of the `RoomState` type and status-bar colors but is not currently entered.

Auto-rejoin (`useLiveKitRoom` -> `useSessionActions.handleAutoRejoin`, decision and experiment in `specs/contracts/livekit.md`): when livekit-client emits `Disconnected` with no recoverable path — its built-in reconnect policy is exhausted (observed: `reason` is `undefined` after ~47 s of outage) or the reconnect was rejected — the reason is routed as *unrecoverable* unless it is `CLIENT_INITIATED` (explicit leave/close/unmount), `PARTICIPANT_REMOVED` / `ROOM_CLOSED` (server-side removal -> `handleRemoved`, landing notice) or `DUPLICATE_IDENTITY` (another tab with the same identity). `handleRemoved` resets the stores and LiveKit params purely client-side (the server already marked the session left), shows the neutral notice ("You have been disconnected from the room") immediately and refines it with a one-shot diagnostic rejoin — kick and close are indistinguishable from the disconnect reason alone (both arrive as `PARTICIPANT_REMOVED`): `403 PARTICIPANT_KICKED` -> "You have been removed from the room by the owner", `410 ROOM_UNAVAILABLE` -> "The room was closed by the owner", `410 ROOM_EXPIRED` / `404` -> "The room is no longer available", and any other answer keeps the neutral notice; a probe resolving after the user re-joined leaves the new session's screen untouched. `handleAutoRejoin` sets `reconnecting`, calls `api.rejoinRoom(participantId)`, hands the fresh `LiveKitParams` to `useLiveKitRoom`, which reconnects on its own — no page reload — and waits for the room store's `liveConnected` flag (up to 10 s) before the attempt counts as restored: a connect failure or timeout burns the attempt, because the rejoin endpoint never touches LiveKit and an optimistic CONNECTED would dead-end the UI. Retryable failures (transport errors, 5xx, failed or timed-out connects) are retried up to 3 attempts with 1 s / 2 s / 4 s backoff; a terminal API answer (400/403/404/409/410: malformed, kicked, not found, room full, room unavailable/expired) or exhausted attempts reset to the landing screen with `sessionError` (`REJOIN_FAILED_MESSAGE` for exhausted attempts) and no further retries. An explicit leave, a server-side removal or unmount cancels a pending retry loop. `api.request` throws `ApiError` with `status` and envelope `code`; `isTerminalRejoinError` and the removal-notice probe branch on the status/code.

The client persists `{roomId, participantId, inviteToken, role, whipInfo, streamSessionId}` in `localStorage` under `corvoicer_session`; on mount it calls `rejoinRoom(participantId)` and restores connection state.

Explicit leave (`web/src/hooks/useSessionActions.ts`, `handleLeave`): when the user is the owner and a stream is `LIVE`/`AWAITING_STREAM`, the client sets the stream state to `STOPPING` and calls `api.stopStream` before `api.leaveRoom`; viewers never call `stopStream`. Afterwards `resetRoom()`/`resetChat()`/`resetStream()` clear the stores and LiveKit params.

Closing (`web/src/hooks/useSessionActions.ts`, `handleCloseRoom`, surfaced as the owner-only "Close Room" button in `web/src/App.tsx`): the client calls `api.closeRoom` and touches no store on success — the server removes every participant (the owner included) from LiveKit, so the owner's own reset arrives through `onRemoved`/`handleRemoved` just like everyone else's. A failed close surfaces as a `sessionError`.

## Invariants

- A room's `room_id` is a UUID v4 generated at creation; the LiveKit room name equals it.
- A newly created room has `status = 'open'`, `active_stream_session_id = NULL`, and `expires_at = created_at + ROOM_DEFAULT_TTL`; the creator is recorded as the `owner` participant — enforced by `TestCreateRoomInitialState` (service suite).
- All invite joiners are `member`.
- A room is joinable and rejoignable only while `status = 'open'` and `now < expires_at` — enforced by `TestJoinRoomRejectsClosedRoom`, `TestJoinRoomRejectsExpiredRoom` and `TestRejoinRoomRejectsClosedAndExpired` (service suite).
- Active participant count is `COUNT(*) WHERE room_id=? AND left_at IS NULL`; a room accepts at most 16 active participants, and the count check plus the insert/reactivation are atomic: `ParticipantRepository.CreateIfCapacity` (join) and `ParticipantRepository.ClearLeftAtIfCapacity` (rejoin) each run one `BEGIN IMMEDIATE` transaction, so concurrent joins and rejoins never exceed the cap — enforced by `TestJoinRoomRejectsFullRoom`, `TestRejoinRoomRejectsFullRoom` (service suite), `TestCreateIfCapacityConcurrentLimit`, `TestCreateIfCapacityEnforcesSixteen`, `TestClearLeftAtIfCapacityEnforcesCap`, `TestClearLeftAtIfCapacityConcurrentLimit` (sqlite suite), and the cap by `TestConfigConstants` (config suite).
- Only the SHA-256 hash of the invite token is stored; the raw token is returned once at creation — enforced by `TestHashTokenIsSHA256OfToken` (service suite).
- The SPA reads an invite token from the URL — `?token=` first, `#token=` fallback — prefills the join form (`inviteToken` + open join section) and strips the parameter with `history.replaceState`; a URL without a token leaves the landing form unchanged — pinned by `web/src/utils/inviteLink.test.ts` and `web/src/hooks/__tests__/useSessionActions.test.tsx` (web suite).
- Disconnect-reason routing: `CLIENT_INITIATED` and `DUPLICATE_IDENTITY` trigger nothing, `PARTICIPANT_REMOVED` / `ROOM_CLOSED` route to `onRemoved` only (never to auto-rejoin), and every other reason — an absent reason included — routes to `onUnrecoverableDisconnect`; the callback is read through a ref so the handlers registered once in `connect()` never hold a stale closure — pinned by `web/src/hooks/__tests__/useLiveKitRoom.test.tsx` (web suite).
- Auto-rejoin: an unrecoverable disconnect calls `/rooms/rejoin` and hands the fresh `LiveKitParams` to `useLiveKitRoom` (no page reload); an attempt counts as restored only once the transport is up (`liveConnected` within 10 s — a failed or timed-out connect burns the attempt); retryable failures are retried with 1 s / 2 s / 4 s backoff up to 3 attempts; terminal 400/403/404/409/410 answers and exhausted attempts reset to the landing screen with a message and issue no further calls; an explicit leave cancels a pending retry — pinned by `web/src/hooks/__tests__/useSessionActions.test.tsx` (`autoRejoin`) and `web/src/App.test.tsx` (web suite).
- Removal notice: `handleRemoved` resets client-side, shows the neutral notice immediately and refines it with a one-shot diagnostic rejoin (`PARTICIPANT_KICKED` -> "You have been removed from the room by the owner", `ROOM_UNAVAILABLE` -> "The room was closed by the owner", `ROOM_EXPIRED`/`ROOM_NOT_FOUND`/`PARTICIPANT_NOT_FOUND` -> "The room is no longer available"); the probe issues no auto-rejoin and never overwrites a screen the user re-joined — pinned by `web/src/hooks/__tests__/useSessionActions.test.tsx` (`handleRemoved`) (web suite).
- Close reconciliation: the cleanup schedule re-runs the best-effort close effects for closed rooms that are not yet expired — every session still marked active gets `RemoveParticipant` and `left_at`, so a participant a failed close could not disconnect is bounded by the reconciliation interval (5 min) plus the room TTL; open rooms are never touched — enforced by `TestReconcileClosedRoomsReDisconnectsActiveSessions`, `TestReconcileClosedRoomsIsIdempotentForCleanRooms`, `TestReconcileClosedRoomsContinuesWhenRemoveParticipantFails` and `TestReconcileClosedRoomsOnlyTouchesClosedRooms` (service suite).
- The creator's "Copy invite link" copies `${origin}${pathname}?token=<url-encoded raw token>` (`buildInviteLink`, `URLSearchParams` encoding); the sidebar still shows the raw token with its own Copy button — pinned by `web/src/hooks/__tests__/useSessionActions.test.tsx` and `web/src/App.test.tsx` (web suite).
- `GET /api/v1/rooms/{room_id}` exposes room metadata without authentication.
- Leaving marks `left_at`; rejoining clears it only when the room has a free active slot (an already-active rejoin is idempotent, a full room returns `ErrRoomFull`); both are idempotent with respect to the room's active stream slot — enforced by `TestRejoinRoomRejectsFullRoom`, `TestRejoinRoomReactivatesBelowCapacity` and `TestRejoinRoomIsIdempotentWhenAlreadyActiveAtCap` (service suite).
- Rejoin rejects a kicked participant session with `ErrParticipantKicked` (`403 PARTICIPANT_KICKED`); re-entry is only possible through a fresh join with the invite token, which creates a new participant session — enforced by `TestRejoinRoomRejectsKickedSession`, `TestJoinRoomAfterKickCreatesNewSession` (service suite) and `TestRejoinKickedReturns403`, `TestJoinAfterKickCreatesNewSession` (handlers suite).
- When the leaving participant is the active broadcaster, leaving also deletes the ingress and frees the stream slot — enforced by `TestLeaveByBroadcasterEndsStreamAndClearsSlot` (service suite).
- Only the room owner may close a room (`ErrNotOwner` otherwise, `403 NOT_OWNER`), and closing is idempotent: an already-closed room answers `{closed:true}` without repeating effects — enforced by `TestCloseRoomRequiresOwner`, `TestCloseRoomIsIdempotent` (service suite) and `TestCloseRoomRequiresOwner`, `TestCloseRoomIsIdempotent` (handlers suite).
- Closing flips `status = 'closed'` via `RoomRepository.SetStatus` before any disconnect work; after the commit, join and rejoin are rejected with `ErrRoomClosed` (`410 ROOM_UNAVAILABLE`) and the downstream steps (stream end, LiveKit removal, `left_at`) are best-effort with logged failures — enforced by `TestCloseRoomMarksClosedAndDisconnectsActiveParticipants`, `TestCloseRoomContinuesWhenStreamEnderFails`, `TestCloseRoomContinuesWhenRemoveParticipantFails`, `TestJoinRoomAfterClose` (service suite) and `TestJoinAndRejoinAfterCloseReturn410` (handlers suite).
- Closing ends the active stream through `StreamEnder` and marks every active participant (owner included) left and removed from LiveKit — enforced by `TestCloseRoomDelegatesToStreamEnder` (service suite) and `TestCloseRoomByOwnerClosesRoomAndDisconnectsParticipants` (handlers suite).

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
