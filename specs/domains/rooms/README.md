# Rooms

## Purpose

The Rooms domain owns the room lifecycle: admin-gated creation, invite-based joining, rejoining after a reload, leaving, and room metadata. A room is the container for participants, one active stream slot and chat history.

## Key Files

- `server/internal/service/room.go` — `RoomService`: CreateRoom, PreviewRoom, JoinRoom, RejoinRoom, LeaveRoom, CloseRoom, ReconcileClosedRooms, GetRoomInfo, MuteParticipant, KickParticipant
- `server/internal/service/invite.go` — invite token signing, validation and hashing
- `server/internal/api/handlers/rooms.go` — HTTP handlers for rooms, auth validation, leave, close, mute, kick, rejoin
- `server/internal/domain/room.go` — `Room` entity
- `server/internal/domain/participant.go` — `ParticipantSession` entity
- `server/internal/domain/errors.go` — sentinel errors (`ErrRoomNotFound`, `ErrRoomClosed`, `ErrRoomExpired`, `ErrRoomFull`, `ErrInvalidInviteToken`, `ErrNotOwner`, `ErrParticipantKicked`)
- `server/internal/repository/sqlite/rooms.go` — room SQL; active participant count; status flip (`SetStatus`); expiry deletion
- `server/internal/repository/sqlite/participants.go` — participant session SQL; atomic capacity-checked join insert (`CreateIfCapacity`), rejoin reactivation (`ClearLeftAtIfCapacity`), `Kick`
- `server/internal/config/config.go` — `RoomDefaultTTL`, `RoomMaxParticipants`
- `server/internal/config/admin.go` — single and multiple creation keys
- `web/src/hooks/useSessionActions.ts` — create / join / leave / close / removed-session orchestration; auto-rejoin (`handleAutoRejoin`: `rejoinRoom` with bounded retries and terminal-error landing reset); invite-link prefill (`?token=` / `#token=`) on mount; `web/src/hooks/useSessionRestore.ts` — session restore
- `web/src/hooks/useLiveKitRoom.ts` — LiveKit `Room` lifecycle; `Disconnected(reason)` routing to `onRemoved` (server-side removal) or `onUnrecoverableDisconnect` (auto-rejoin)
- `web/src/components/LandingScreen.tsx` — create / join / admin screen and create/join error display, room-closed notice
- `web/src/utils/inviteLink.ts` — invite-link parsing (`parseInviteTokenFromLocation`: `?token=` then `#token=`, with `history.replaceState` cleanup) and link building (`buildInviteLink`)
- `web/src/App.tsx` — header, view selector, mixer and room layout
- `web/src/stores/roomStore.ts` — client room state, localStorage session and the `liveConnected` transport mirror
- `web/src/services/api.ts` — `validateAdminToken`, `createRoom`, `previewRoom`, `joinRoom`, `rejoinRoom`, `leaveRoom`, `closeRoom`, `muteParticipant`, `kickParticipant`

## Core Types

- `domain.Room` — `server/internal/domain/room.go`.
- `service.RoomInfo` — the `GET /api/v1/rooms/{room_id}` payload (`server/internal/service/room.go`).
- `RoomState` — the client room state union in `web/src/types/index.ts`.

## Flow

```
Create (admin-gated):
  validateAdminToken(admin_token) ──► {valid:true}
  CreateRoom(owner_display_name, admin_token, name?, mode?)
    -> roomId and ownerSessionId = distinct UUIDs, public identity = p_ + independent UUID, expiresAt = now + TTL
    -> inviteToken = HMAC token (see invite-tokens.md), inviteTokenHash = SHA-256
    -> INSERT rooms(open), INSERT participant_sessions(role=owner)
    <- {name, mode, expires_at, room_id, invite_token, invite_url, owner_session_id, livekit_token, livekit_url}

Join (invite):
  PreviewRoom(invite_token) -> summary without reserving a seat
  JoinRoom(invite_token, display_name)
    -> validate HMAC + expiry -> roomId
    -> room must be status 'open' and now < expires_at
    -> CreateIfCapacity(participant, maxParticipants): one BEGIN IMMEDIATE
       transaction, active participants (left_at IS NULL) < maxParticipants
       -> INSERT participant_sessions(role=member), else ErrRoomFull
    <- {name, mode, expires_at, room_id, participant_session_id, livekit_token, livekit_url, role,
        muted_by_owner, active_stream?}

Join by invite link (SPA, before calling JoinRoom):
  user opens /?token=<raw> or /#token=<raw>
    parseInviteTokenFromLocation(): ?token= first, then #token=
    -> history.replaceState strips the token parameter (other query params kept)
    -> landing: inviteToken prefilled, showJoin = true
    -> manual paste still works and can replace the prefilled token
  creator header: the "Invite" link icon copies ${origin}${pathname}?token=<url-encoded raw>
    (buildInviteLink uses URLSearchParams. The owner can also copy the raw code.)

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
    retryable failures: up to 3 attempts, backoff 1s / 2s
    terminal 400/403/404/410 -> clear session and show message
    409 or attempts exhausted -> retain session for manual retry or forget

Leave:
  LeaveRoom(participant_session_id)
    -> set left_at = now
    -> if owner or assigned broadcaster exits, cancel delegation and initiate source retirement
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
       LiveKit RemoveParticipant(public_id) -> mark left only on success
       on error log and continue with the next participant
    <- {closed:true}

Close reconciliation (background, cmd/server/main.go ticker, the same
5-minute cadence as the cleanup runner):
  ReconcileClosedRooms()
    -> for each room with status 'closed' and not yet expired
       (RoomRepository.ListClosedNotExpired):
         for each session still active (left_at IS NULL):
           retry removal by public ID, then set left_at only on success
         also check for a remaining broadcast in the closed room
    -> idempotent: a fully processed closed room has no active sessions left

Kick (owner only):
  KickParticipant(room_id, requesterSessionID, targetPublicID)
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
CONNECTED --unrecoverable LiveKit disconnect--> CONNECTED (auto-rejoin: rejoinRoom -> new lkParams -> reconnect, <= 3 attempts, backoff 1s/2s)
CONNECTED --auto-rejoin terminal error (400/403/404/410)--> NOT_CONNECTED (clear session, show error)
CONNECTED --409 or attempts exhausted--> NOT_CONNECTED (retry or forget)
```

`CONNECTED` records a successful API entry. The UI also checks `liveConnected` and `reconnecting`. Signal or transport reconnection sets `reconnecting` until recovery. A disconnect clears tracks, participants and the LiveKit room reference. The client does not enter the declared `DISCONNECTED` state.

On unrecoverable disconnect or an initial connect failure, `handleAutoRejoin` fetches new LiveKit parameters. Each attempt waits up to ten seconds for `liveConnected`. A rejected or timed-out connection consumes the attempt. A failed connection inside this loop cannot start another loop. See [disconnect routing](../../contracts/livekit.md).

Session recovery follows these rules in `useSessionActions` and `useSessionRestore`.

- On reload, read `corvoicer_session` from localStorage. An invitation takes precedence over ordinary restore. Confirm the room and participant through `rejoinRoom`. Restore saved OBS data only when the response grants the same `active_stream` in `starting` or `active` state. Ignore stale responses if the saved session was replaced or marked for exit.
- Network failures, timeouts, 429 and 5xx allow three attempts in total with waits of 1 s and 2 s. Each rejoin, stop and leave request has a 15 s timeout. On exhaustion or `409 ROOM_FULL`, keep the session for manual retry or explicit local discard. Clear it on terminal 400/403/404/410. An explicit leave, server removal or unmount cancels automatic reconnect.
- On explicit leave, disconnect voice and reset the runtime stores immediately. Before waiting for the server, persist `leaving: true` with the room ID, participant ID and role, clearing invitation and OBS data. An owner or verified delegate with a stream session attempts `stopStream` once unless already stopping, then calls `leaveRoom` even if stop failed. Viewers skip stop. Until confirmation, warn that OBS may still broadcast. After a temporary failure or reload, retry only `leaveRoom`, even when an invite is present. Clear the pending record on `left: true`, a definitive refusal or explicit discard. Discarding a record does not terminate a remote broadcast. Recovery across reloads requires working browser storage.

The owner confirms **Close for everyone** in `RoomActionsRow`. `handleCloseRoom` calls `api.closeRoom`. Success leaves local reset to the same LiveKit removal callback used by other participants. On failure the client reports the error.

## Invariants

- A room's `room_id` is a UUID v4 generated at creation; the LiveKit room name equals it.
- A newly created room has `status = 'open'`, `active_stream_session_id = NULL`, and `expires_at = created_at + ROOM_DEFAULT_TTL`; the creator is recorded as the `owner` participant — enforced by `TestCreateRoomInitialState` (service suite).
- Name and mode are immutable. The default name is empty and the default mode is `stream`. Only Stream supports the local Playing/Watching choice.
- All invite joiners are `member`.
- Join and rejoin check `status = 'open'` and `now < expires_at` before the capacity transaction. Only capacity and the participant write are atomic together — enforced by `TestJoinRoomRejectsClosedRoom`, `TestJoinRoomRejectsExpiredRoom` and `TestRejoinRoomRejectsClosedAndExpired` (service suite).
- Active participant count is `COUNT(*) WHERE room_id=? AND left_at IS NULL`; a room accepts at most 16 active participants, and the count check plus the insert/reactivation are atomic: `ParticipantRepository.CreateIfCapacity` (join) and `ParticipantRepository.ClearLeftAtIfCapacity` (rejoin) each run one `BEGIN IMMEDIATE` transaction, so concurrent joins and rejoins never exceed the cap — enforced by `TestJoinRoomRejectsFullRoom`, `TestRejoinRoomRejectsFullRoom` (service suite), `TestCreateIfCapacityConcurrentLimit`, `TestCreateIfCapacityEnforcesSixteen`, `TestClearLeftAtIfCapacityEnforcesCap`, `TestClearLeftAtIfCapacityConcurrentLimit` (sqlite suite), and the cap by `TestConfigConstants` (config suite).
- SQLite stores only the invite hash. The creation response includes the raw token. The owner’s browser can retain it for sharing until exit. See `TestHashTokenIsSHA256OfToken`.
- The SPA reads an invite token from the URL — `?token=` first, `#token=` fallback — prefills the join form (`inviteToken` + open join section) and strips the parameter with `history.replaceState`; a URL without a token leaves the landing form unchanged — pinned by `web/src/utils/inviteLink.test.ts` and `web/src/hooks/__tests__/useSessionActions.test.tsx` (web suite).
- Disconnect-reason routing: `CLIENT_INITIATED` and `DUPLICATE_IDENTITY` trigger nothing, `PARTICIPANT_REMOVED` / `ROOM_CLOSED` route to `onRemoved` only (never to auto-rejoin), and every other reason — an absent reason included — routes to `onUnrecoverableDisconnect`; the callback is read through a ref so the handlers registered once in `connect()` never hold a stale closure — pinned by `web/src/hooks/__tests__/useLiveKitRoom.test.tsx` (web suite).
- The web tests in `web/src/hooks/__tests__/useSessionActions.test.tsx`, `web/src/hooks/__tests__/useSessionRestore.test.tsx` and `web/src/App.test.tsx` cover bounded rejoin, transport confirmation, manual recovery, exit retries and cancellation.
- Removal notice: `handleRemoved` resets client-side, shows the neutral notice immediately and refines it with a one-shot diagnostic rejoin (`PARTICIPANT_KICKED` -> "You have been removed from the room by the owner", `ROOM_UNAVAILABLE` -> "The room was closed by the owner", `ROOM_EXPIRED`/`ROOM_NOT_FOUND`/`PARTICIPANT_NOT_FOUND` -> "The room is no longer available"); the probe issues no auto-rejoin and never overwrites a screen the user re-joined — pinned by `web/src/hooks/__tests__/useSessionActions.test.tsx` (`handleRemoved`) (web suite).
- Every five minutes `ReconcileClosedRooms` retries failed participant cleanup and stream retirement in closed, unexpired rooms. An unsuccessful removal leaves the participant active for a later pass. See `TestReconcileClosedRoomsContinuesWhenRemoveParticipantFails` and `TestReconcileClosedRoomsOnlyTouchesClosedRooms`.
- Invite copies the same-origin link. The owner can also select the raw guest code and see the expiry. The SPA strips the incoming token before preview and accepts same-origin links or raw codes.
- The unauthenticated room summary returns only `room_id`, `status`, boolean `active_stream` and `participant_count`. A valid invitation is required to preview the name, mode and capacity.
- Leaving records `left_at`. Rejoining an already active participant preserves authority. Reactivating after an explicit departure needs free capacity and never restores a lost delegation.
- Rejoin rejects a kicked participant session with `ErrParticipantKicked` (`403 PARTICIPANT_KICKED`); re-entry is only possible through a fresh join with the invite token, which creates a new participant session — enforced by `TestRejoinRoomRejectsKickedSession`, `TestJoinRoomAfterKickCreatesNewSession` (service suite) and `TestRejoinKickedReturns403`, `TestJoinAfterKickCreatesNewSession` (handlers suite).
- Departure by the owner or delegate retires the active Ingress. Removal of the delegate has the same effect. An unrelated departure preserves assignment and slot. See `TestDelegation`.
- Only the room owner may close a room (`ErrNotOwner` otherwise, `403 NOT_OWNER`), and closing is idempotent: an already-closed room answers `{closed:true}` without repeating effects — enforced by `TestCloseRoomRequiresOwner`, `TestCloseRoomIsIdempotent` (service suite) and `TestCloseRoomRequiresOwner`, `TestCloseRoomIsIdempotent` (handlers suite).
- Closing flips `status = 'closed'` via `RoomRepository.SetStatus` before any disconnect work; after the commit, join and rejoin are rejected with `ErrRoomClosed` (`410 ROOM_UNAVAILABLE`) and the downstream steps (stream end, LiveKit removal, `left_at`) are best-effort with logged failures — enforced by `TestCloseRoomMarksClosedAndDisconnectsActiveParticipants`, `TestCloseRoomContinuesWhenStreamEnderFails`, `TestCloseRoomContinuesWhenRemoveParticipantFails`, `TestJoinRoomAfterClose` (service suite) and `TestJoinAndRejoinAfterCloseReturn410` (handlers suite).
- Close initiates broadcast retirement and attempts to disconnect all active participants, including the owner. It does not wait for background retries. See `TestCloseRoomDelegatesToStreamEnder` and `TestCloseRoomByOwnerClosesRoomAndDisconnectsParticipants`.

## Configuration

| Parameter | Source | Default | Notes |
| --- | --- | --- | --- |
| `ROOM_DEFAULT_TTL` | env (Go duration) | `24h` | Applied at creation; also embedded in the invite token expiry |
| `RoomMaxParticipants` | constant in `config.Load` | `16` | Active participant cap; mirrored by `deploy/config/livekit.yaml` `room.max_participants` |
| `ADMIN_TOKEN` or `ADMIN_TOKENS` | env (exactly one, >= 8 bytes per key) | — | Gates room creation |
| `INVITE_TOKEN_SECRET` | env (required, >= 32 bytes) | — | Signs invite tokens |

Defaults and the required-secret rules are enforced by `TestLoadDefaults`, `TestLoadRejectsShortAdminToken` and `TestLoadRejectsShortInviteSecret` (config suite); the constant cap by `TestConfigConstants` (config suite).

## Extension Points

- Add room metadata by extending `domain.Room` and the `rooms` table via a new migration (never edit an applied migration).
- Add a new role by extending the `role` CHECK constraint in a migration and the role handling in `RoomService`.
- New lifecycle actions belong in `RoomService`; expose them through a handler in `server/internal/api/handlers/rooms.go`.

## Related Specs

- [Invite Tokens](invite-tokens.md) — token format and validation rules
- [Cinema](../cinema.md) — owner controls and guest participation
- [Participants](../participants/README.md) — participant session lifecycle
- [Streaming](../streaming/README.md) — who may start a stream and slot ownership
- [HTTP API](../../contracts/http-api.md) — room endpoints and error codes
- [Persistence](../../contracts/persistence.md) — rooms and participant_sessions schema
- [ADR-004](../../decisions/004-hmac-invite-tokens.md) — why signed stateless invites
