# Data Flow

## Context

Corvoicer has one HTTP control plane (the Go API) and two real-time planes (LiveKit for media/signaling/chat transport, SQLite for persistence). Understanding which data travels on which path is required to change any endpoint without breaking the stream slot, chat delivery, or the live participant list.

## HTTP Request Lifecycle

All requests pass through one middleware chain (`server/cmd/server/main.go`):

```
client ──► Metrics ──► RequestID ──► Recovery ──► Logger ──► CORS ──► RateLimit ──► http.ServeMux ──► handler ──► service ──► repository ──► SQLite
               │                        │           │          │           │
               │                        │           │          │           └ limits /api/v1/ per IP (except the LiveKit webhook); 429 when a bucket is empty
               │                        │           │          └ exact Origin match against ALLOWED_ORIGINS (empty = no CORS headers); allowed preflight OPTIONS short-circuits with 204
               │                        │           └ logs method,path,status,duration_ms,remote,request_id
               │                        └ 16-byte hex X-Request-ID header set before inner handlers run
               └ counts corvoicer_http_requests_total{method,code} and the latency histogram
```

- `Metrics` (`server/internal/metrics`) is outermost: it counts every request and records its latency, so responses produced by every inner layer — including the rate limiter's `429` rejections and the `500`s `Recovery` writes for panics — are counted with their real status code. `GET /metrics` serves the Prometheus exposition (see [network-topology.md](network-topology.md)).
- `Recovery` converts a handler panic into a logged stack trace and `500 {"error":{"code":"INTERNAL_ERROR",...}}` — enforced by `TestRecoveryReturnsJSONErrorEnvelope` (middleware suite).
- `CORS` is allow-list based: with `ALLOWED_ORIGINS` empty it emits no CORS headers (same-origin only); with a list, an exact `Origin` match gets the echoed `Access-Control-Allow-Origin`, methods/headers allows and `Vary: Origin`, and preflight `OPTIONS` is answered with `204 No Content` without calling the next handler — enforced by `TestCORSHeaders` / `TestCORSPreflightShortCircuits` / `TestCORSEmptyAllowedListEmitsNoHeaders` / `TestCORSUnknownOriginGetsNoHeaders` (middleware suite).
- The SPA is served by `GET /` (embedded `dist`), with unknown paths falling back to `index.html` for client-side routing.

## Flow: Room Creation

```
Browser ──POST /api/v1/auth/validate-admin-token {admin_token}──► RoomHandler.ValidateAdminToken
   └─ constant-time compare with ADMIN_TOKEN ──► {valid:true|false}

Browser ──POST /api/v1/rooms {owner_display_name, admin_token}──► RoomHandler.CreateRoom
   ├─ validate display name 1..50, constant-time admin token compare
   └─► RoomService.CreateRoom
         ├─ roomID = uuid v4, ownerSessionID = uuid v4, expiresAt = now + ROOM_DEFAULT_TTL
         ├─ inviteToken = InviteService.GenerateToken(roomID, expiresAt); hash = SHA-256
         ├─ INSERT rooms (status 'open', invite_token_hash, owner_session_id, active_stream_session_id NULL)
         └─ INSERT participant_sessions (role 'owner')
   ◄── 201 {room_id, invite_token, invite_url, owner_session_id, livekit_token, livekit_url}
```

The resulting room state is enforced by `TestCreateRoomInitialState` (service suite).

## Flow: Join / Rejoin

```
POST /api/v1/rooms/join {invite_token, display_name}
  ├─ InviteService.ValidateToken: base64url decode -> HMAC verify -> expiry check -> roomID
  ├─ load room; require status = 'open' and now < expires_at
  ├─ CreateIfCapacity: BEGIN IMMEDIATE tx -> COUNT active participants (left_at IS NULL); count >= maxParticipants (16) -> rollback + 409 ROOM_FULL; else INSERT participant_sessions (role 'member') -> commit
  └─ if room.active_stream_session_id set, include active_stream {stream_session_id, state}
  ◄── {room_id, participant_session_id, livekit_token, livekit_url, role, muted_by_owner, active_stream?}

POST /api/v1/rooms/rejoin {participant_session_id}
  ├─ load participant; load room; require 'open' and not expired
  ├─ ClearLeftAtIfCapacity: BEGIN IMMEDIATE tx -> already active? idempotent success; else COUNT active participants (left_at IS NULL); count >= maxParticipants (16) -> rollback + 409 ROOM_FULL; else clear left_at -> commit
  └─ include active_stream only when this participant is the broadcaster
```

`livekit_token` is minted after the service call by `TokenService.GenerateToken` (1-hour validity). The gates are enforced by `TestJoinRoomRejects*` and `TestRejoinRoomRejectsClosedAndExpired` (service suite).

## Flow: Stream Start / Stop

```
POST /api/v1/rooms/{id}/stream/start {participant_session_id}
  ├─ StreamService.StartStream: require requester == room.owner_session_id (else 403 NOT_OWNER)
  ├─ room-status gate: room.status == 'open' (else 410 ROOM_UNAVAILABLE)
  ├─ fast pre-check: room.active_stream_session_id == NULL (else 409 STREAM_SLOT_OCCUPIED)
  ├─ stream_id = uuid; ClaimActiveStream: UPDATE rooms SET active_stream_session_id = ? WHERE room_id = ? AND active_stream_session_id IS NULL (0 rows -> 409 STREAM_SLOT_OCCUPIED)
  ├─ IngressService.CreateWHIPIngress(roomID) -> ingress_id, stream_key, url, identity "stream:<room_id>"   (failure: ClearActiveStream on a detached bounded context)
  ├─ INSERT stream_sessions (state 'starting', ingress_id, ingress_participant_identity)   (failure: delete ingress + ClearActiveStream, both on a detached bounded context)
  ├─ broadcaster re-check: participants.GetByID after the insert — a session that has left (or is gone) runs EndActiveStream on a detached bounded context (delete ingress + end session + release slot) and answers 409 BROADCASTER_GONE; a transient lookup failure is logged and the start proceeds
  └─ whip_url = WHIP_BASE_URL if configured else ingress url
  ◄── {stream_session_id, whip_url, whip_bearer_token, ingress_id, ingress_participant_identity}

POST /api/v1/rooms/{id}/stream/stop {participant_session_id, stream_session_id}
  ├─ require stream.participant_session_id == requester (else 403 NOT_BROADCASTER)
  ├─ require stream.room_id == {id} (else 404 STREAM_NOT_FOUND / ErrStreamNotActive)
  └─ StreamService.EndActiveStream(stream):
        ├─ IngressService.DeleteIngress(ingress_id)  (log and continue on failure)
        └─ on a detached bounded context (context.WithoutCancel + timeout):
              ├─ UPDATE stream_sessions SET ended_at=now, state='stopped'
              └─ ClearActiveStream(room_id, stream_session_id): UPDATE rooms SET active_stream_session_id = NULL WHERE room_id = ? AND active_stream_session_id = ?  (always attempted, even when streams.End fails)
```

## Flow: Leave and Automatic Stream Termination

```
POST /api/v1/rooms/{id}/leave {participant_session_id}
  ├─ set participant.left_at = now
  ├─ load room; if active stream broadcaster == leaving participant:
  │     └─ StreamEnder.EndActiveStream(stream) — RoomService delegates to StreamService:
  │           delete LiveKit ingress (log failures) -> on a detached bounded context: end stream session (state 'stopped', ended_at) -> ClearActiveStream(room_id, stream_session_id) (always attempted, even when End fails)
  └─ 200 {left:true}

LiveKit webhook POST /api/v1/webhook/livekit
  ├─ webhook.ReceiveWebhookEvent validates signature with LIVEKIT_API_KEY/SECRET
  ├─ ignore all events except ingress_ended
  ├─ match ingress participant identity prefix "stream:"
  ├─ StreamService.EndActiveStreamByIngress(ingress_id):
  │     lookup stream by ingress_id WHERE ended_at IS NULL (ErrStreamNotActive ignored)
  │     -> persistence termination (no outbound DeleteIngress: the ingress already ended)
  │     -> on a detached bounded context: end stream session (state 'stopped', ended_at) -> ClearActiveStream(room_id, stream_session_id) (always attempted, even when End fails)
  └─ no outbound LiveKit call; always 200 (avoid LiveKit retries)
```

The termination sequence (delete ingress -> end session -> clear slot) exists only in `StreamService` (`EndActiveStream` / `endStream`); `StopStream`, `LeaveRoom` and `CloseRoom` (through the `StreamEnder` interface) and the webhook (through `EndActiveStreamByIngress`, which skips the outbound `DeleteIngress`) all call it — enforced by `TestEndActiveStreamRunsDeleteEndClearInOrder`, `TestStopStreamRunsDeleteEndClearInOrder`, `TestEndActiveStreamByIngressEndsStream`, `TestEndActiveStreamReleasesSlotEvenWhenEndFails`, `TestEndActiveStreamPersistenceSurvivesCancelledCallerContext`, `TestLeaveByBroadcasterDelegatesToStreamEnder` and `TestCloseRoomDelegatesToStreamEnder` (service suite).

Client-side, `useLiveKitRoom` maps the `stream:<room_id>` participant appearing to `LIVE` and disconnecting to `FAILED` (unless `STOPPING`). Broadcaster-leave cleanup is enforced by `TestLeaveByBroadcasterEndsStreamAndClearsSlot` (service suite).

## Flow: Close Room (owner)

```
POST /api/v1/rooms/{id}/close {participant_session_id}
  ├─ RoomService.CloseRoom: require requester == room.owner_session_id (else 403 NOT_OWNER); room must exist (else 404 ROOM_NOT_FOUND)
  ├─ already closed -> 200 {closed:true} without further effects (idempotent)
  ├─ SetStatus(room_id, 'closed')                                     (authoritative commit)
  ├─ re-read the active stream from the repository (streams.GetActiveByRoom(room_id)) after the commit —
  │     deliberately not from the pre-close snapshot, so a start that claimed the slot while the close
  │     was in flight is still seen (ErrStreamNotActive simply means there is no stream)
  │     └─ if a stream is found -> StreamEnder.EndActiveStream(stream) — RoomService delegates to StreamService:
  │           delete LiveKit ingress (log failures) -> detached bounded context: end stream session (state 'stopped', ended_at) -> ClearActiveStream(room_id, stream_session_id)
  │           (EndActiveStream failure is logged and the close continues)
  └─ for each active participant (owner included):
        ├─ LiveKit RoomServiceClient.RemoveParticipant(room_id, participant_session_id)
        │     (list participants first; a participant LiveKit no longer knows is a no-op — idempotent removal)
        ├─ removal failed -> the participant is deliberately NOT marked left: the session stays active so
        │     the close-reconciliation pass retries the disconnect + left_at pair until the room expires
        │     (failure logged, close continues)
        └─ removal succeeded -> set participant.left_at = now (failure logged, close continues)
  ◄── 200 {closed:true}

every client (owner included) ──LiveKit removes the participant──► RoomEvent.Disconnected(reason=PARTICIPANT_REMOVED|ROOM_CLOSED)
  └─ useLiveKitRoom fires onRemoved -> useSessionActions.handleRemoved: reset stores + LiveKit params (no server call — the server already set left_at)
       └─ landing screen shows "The room was closed by the owner" notice
```

After the status commit, join and rejoin answer `410 ROOM_UNAVAILABLE` (the `ErrRoomClosed` gate; the invite token itself may still validate). The owner's SPA initiates the close (`api.closeRoom`) but resets its own session only through the removal callback — the same path every other participant takes. The close-reconciliation pass (cleanup schedule) re-runs both best-effort effects and additionally ends any active stream still attached to a closed room — the residual of a start slipping past the close's post-commit re-read (see Invariants). The flow is enforced by `TestCloseRoom*` and `TestJoinRoomAfterClose` (service suite), `TestCloseRoom*` and `TestJoinAndRejoinAfterCloseReturn410` (handlers suite).

## Flow: Kick Participant (owner)

```
POST /api/v1/rooms/{id}/participants/{target_session_id}/kick {participant_session_id}
  ├─ RoomHandler.KickParticipant: MISSING_ROOM_ID / MISSING_PARTICIPANT_ID / MISSING_REQUESTER_ID (400)
  ├─ RoomService.KickParticipant:
  │    ├─ room must exist (else 404 ROOM_NOT_FOUND); requester == room.owner_session_id (else 403 NOT_OWNER)
  │    ├─ self-kick / target in another room -> plain error (500 KICK_FAILED)
  │    ├─ target must exist (else 404 PARTICIPANT_NOT_FOUND)
  │    ├─ already left -> 200 {kicked:true} without further effects (idempotent)
  │    ├─ LiveKit RoomServiceClient.RemoveParticipant(room_id, target_session_id)
  │    │     (list participants first; a participant LiveKit no longer knows is a no-op; error -> 500 KICK_FAILED, no DB write)
  │    └─ ParticipantRepository.Kick: one UPDATE sets left_at = now and kicked = 1
  ◄── 200 {kicked:true}

kicked client ──LiveKit removes the participant──► RoomEvent.Disconnected(reason=PARTICIPANT_REMOVED)
  └─ useLiveKitRoom fires onRemoved -> useSessionActions.handleRemoved: reset stores + LiveKit params (no server call)
       └─ landing screen notice

kicked session tries to come back:
  POST /api/v1/rooms/rejoin {participant_session_id = kicked}
    └─ RejoinRoom: participant.kicked -> 403 PARTICIPANT_KICKED (ClearLeftAtIfCapacity also refuses to reactivate kicked = 1)
  POST /api/v1/rooms/join {same invite token} -> new participant session (the only re-entry path)
```

The flow is enforced by `TestKick*`, `TestRejoinRoomRejectsKickedSession`, `TestJoinRoomAfterKickCreatesNewSession` (service suite), `TestKick*`, `TestRejoinKickedReturns403`, `TestJoinAfterKickCreatesNewSession` (handlers suite) and `TestKick*`, `TestClearLeftAtIfCapacityRejectsKicked` (sqlite suite). The owner's participant list drops the kicked member through LiveKit's `ParticipantDisconnected` event; `web/src/components/Participants.tsx` renders the kick button next to mute.

## Flow: Auto-rejoin after an unrecoverable LiveKit disconnect

```
livekit-client emits RoomEvent.Disconnected(reason)
  ├─ reason in {CLIENT_INITIATED, DUPLICATE_IDENTITY} -> no callback (explicit leave/close/unmount, duplicate tab)
  ├─ reason in {PARTICIPANT_REMOVED, ROOM_CLOSED} -> onRemoved -> handleRemoved (landing notice, no auto-rejoin)
  └─ any other reason, including an absent one (reconnect policy exhausted, rejected token)
        └─ onUnrecoverableDisconnect -> useSessionActions.handleAutoRejoin
              ├─ set reconnecting = true
              ├─ POST /api/v1/rooms/rejoin {participant_session_id}
              │     ├─ 200 {livekit_url, livekit_token, ...} -> setLkParams(...) -> useLiveKitRoom reconnects (no page reload)
              │     ├─ transport failure / 5xx -> wait backoff (1s, 2s, 4s); up to 3 attempts, then landing + REJOIN_FAILED_MESSAGE
              │     └─ terminal 400/403/404/409/410 -> landing + sessionError (stop retrying)
              └─ explicit leave / handleRemoved / unmount cancels the pending loop
```

Experiment evidence and the `Disconnected(reason)` table live in `specs/contracts/livekit.md` ("Reconnect and token expiry"); pinned by `web/src/hooks/__tests__/useLiveKitRoom.test.tsx`, `web/src/hooks/__tests__/useSessionActions.test.tsx` and `web/src/App.test.tsx` (web suite).

## Flow: Chat

```
Send:
  ChatPanel -> onSend -> useChatActions.handleSendChat
    1. useChat.sendMessage: optimistic local message (not_persisted: true), client_message_id = crypto.randomUUID()
    2. room.localParticipant.sendChatMessage(text)  ── LiveKit data channel ──► other participants (RoomEvent.ChatMessage)
    3. POST /api/v1/rooms/{id}/messages {participant_session_id, client_message_id, text}
         -> INSERT chat_messages (UNIQUE(room_id, client_message_id)); enforce max 5000 per room by deleting oldest
         -> 201 {message_id, persisted_at}
    4. chatStore.markPersisted(client_message_id)  (clears the not_persisted marker)

History:
  First page: useChat.loadHistory -> GET /api/v1/rooms/{id}/messages?limit=100
     -> messages returned ORDER BY created_at DESC (default/max limit 100)
     -> chatStore.loadMessages reverses to chronological order
     -> hasMoreHistory = (page length === HISTORY_PAGE_LIMIT)
  Older pages (client-side paging, same server contract):
     ChatPanel near-top scroll -> useChat.loadOlder (guarded: no in-flight page, hasMoreHistory=true)
     -> GET /api/v1/rooms/{id}/messages?limit=100&before=<oldest persisted message_id>
     -> chatStore.prependMessages reverses the page, dedupes by message_id/client_message_id,
        prepends it and stores the new hasMoreHistory
     -> ChatPanel shifts scrollTop by the scrollHeight delta (scroll anchor, no visual jump)
     -> a short page sets hasMoreHistory=false; further scrolls issue no request
  New messages: autoscroll only while the reader is at (or near) the bottom edge
```

Client history paging never changes the wire contract — the page size and cursor use the existing `limit`/`before` query parameters, and dedupe plus `hasMoreHistory` live entirely in `chatStore`/`useChat`. The paging rules are pinned by `chatStore.test.ts`, `useChat.test.tsx`, `ChatPanel.test.tsx` and `api.test.ts` (web suite).

Incoming chat messages are stored keyed by `client_message_id` (the dedupe key) and stay real-time even when persistence fails (`not_persisted` marker). Persistence rules are enforced by `TestSendMessage*` and `TestChatMessageUniquePerRoom`.

## Media Paths

```
Video:  OBS (WHIP) ──► LiveKit Ingress (port 7985) ──► LiveKit Room (participant "stream:<room_id>") ──► viewers
Voice:  participant mic track ──► LiveKit Room ──► other participants
Chat:   participant ──► LiveKit chat (RoomEvent.ChatMessage) ──► other participants
History: participant ──► Control API ──► SQLite
```

## Invariants

- A room has at most one active stream: `rooms.active_stream_session_id` is claimed atomically by `StartStream` (`ClaimActiveStream`) and cleared only when held by the ending stream (`ClearActiveStream`) — always through `StreamService` (`EndActiveStream` for `StopStream` and `LeaveRoom`, `EndActiveStreamByIngress` for the `ingress_ended` webhook) — slot exclusivity enforced by `TestStartStreamRejectsOccupiedSlot` and `TestStartStreamConcurrentSingleWinner` (service suite), conditional release by `TestClearActiveStreamOnlyReleasesOwningStream` (sqlite suite), slot release by `TestStopStreamEndsSessionAndFreesSlot` and `TestLeaveByBroadcasterEndsStreamAndClearsSlot` (service suite).
- Stream termination is one sequence in `StreamService` (`endStream`: `DeleteIngress` -> `streams.End` -> `rooms.ClearActiveStream`); `StopStream` and `LeaveRoom` (through `StreamEnder`) run the full sequence, while the webhook (`EndActiveStreamByIngress`) skips the outbound `DeleteIngress` because `ingress_ended` means the ingress is already gone. The persistence steps (`streams.End` + `ClearActiveStream`) run on a detached bounded context and the slot is released even when `streams.End` fails — enforced by `TestEndActiveStreamRunsDeleteEndClearInOrder`, `TestEndActiveStreamContinuesWhenIngressDeleteFails`, `TestEndActiveStreamReleasesSlotEvenWhenEndFails`, `TestEndActiveStreamPersistenceSurvivesCancelledCallerContext`, `TestStopStreamRunsDeleteEndClearInOrder`, `TestEndActiveStreamByIngressEndsStream` and `TestLeaveByBroadcasterDelegatesToStreamEnder` (service suite).
- Stream start compensations (release the claimed slot on ingress creation failure; delete the ingress and release the slot on stream-row insert failure) run on a detached bounded context, so a cancelled request context cannot leak the slot — enforced by `TestStartStreamIngressFailureReleasesSlot`, `TestStartStreamRowFailureDeletesIngressAndReleasesSlot`, `TestStartStreamIngressFailureReleasesSlotOnDetachedContext` and `TestStartStreamRowFailureCompensatesOnDetachedContext` (service suite). A broadcaster leave landing between the slot claim and the stream-row insert cannot end the stream (the leave path resolves it from the room slot and cannot see a not-yet-inserted row), so `StartStream` re-checks the broadcaster after the insert and tears the stream down on a detached bounded context when the session has left or is gone, answering `409 BROADCASTER_GONE`; a transient lookup failure is logged and the start proceeds — enforced by `TestStartStreamAbortsWhenBroadcasterLeftDuringStart`, `TestStartStreamKeepsRunningWhenBroadcasterCheckFails` (service suite) and `TestStartStreamHandlerBroadcasterGoneReturns409` (handlers suite).
- `StopStream` rejects a stream session whose `room_id` differs from the path room with `ErrStreamNotActive` (no side effects) — enforced by `TestStopStreamRejectsForeignRoom` (service suite).
- Only the room owner can start a stream; only an open, unexpired room accepts starts (a closed room answers `ErrRoomClosed`, an expired-but-open room answers `ErrRoomExpired` — the same gates Join/Rejoin apply); only the stream's broadcaster can stop it — enforced by `TestStartStreamRequiresOwner`, `TestStartStreamRejectsClosedRoom`, `TestStartStreamRejectsExpiredRoom` and `TestStopStreamRequiresBroadcaster` (service suite).
- The `stream:<room_id>` participant identity is the single client-side signal for stream liveness.
- The webhook always responds `200`; invalid signatures and unknown events are ignored without side effects.
- Chat delivery is real-time via LiveKit; persistence via the Control API is best-effort and surfaced as `not_persisted` in the UI.
- Chat history paging is client-side over the existing `?limit`/`?before` contract: `loadOlder` is guarded against parallel and exhausted requests (`hasMoreHistory=false`), prepended pages are deduped by `message_id`/`client_message_id`, and the scroll position is anchored by the `scrollHeight` delta — enforced by `chatStore.test.ts`, `useChat.test.tsx` and `ChatPanel.test.tsx` (web suite).
- The active-participant count is computed as `COUNT(*) WHERE room_id=? AND left_at IS NULL`; a room accepts at most 16 active participants, and the count check plus the insert/reactivation are atomic: `CreateIfCapacity` (join) and `ClearLeftAtIfCapacity` (rejoin) each run one `BEGIN IMMEDIATE` transaction, so concurrent joins and rejoins never exceed the cap — enforced by `TestJoinRoomRejectsFullRoom`, `TestRejoinRoomRejectsFullRoom` (service suite), `TestCreateIfCapacityConcurrentLimit`, `TestCreateIfCapacityEnforcesSixteen`, `TestClearLeftAtIfCapacityEnforcesCap` and `TestClearLeftAtIfCapacityConcurrentLimit` (sqlite suite).
- Leaving sets `left_at`; rejoining clears it only when the room has a free active slot (already-active rejoin is idempotent); the room status and expiry gate both — enforced by `TestJoinRoomRejectsClosedRoom`, `TestJoinRoomRejectsExpiredRoom`, `TestRejoinRoomRejectsClosedAndExpired`, `TestRejoinRoomRejectsFullRoom`, `TestRejoinRoomReactivatesBelowCapacity` and `TestRejoinRoomIsIdempotentWhenAlreadyActiveAtCap` (service suite).
- Closing a room is owner-only and idempotent: the status flip (`SetStatus` 'closed') happens before any disconnect work, after which join/rejoin are rejected (`410 ROOM_UNAVAILABLE`), the active stream is re-read from the repository after the commit and ended through `StreamEnder.EndActiveStream`, and every active participant is removed from LiveKit and marked left — downstream failures are logged and never fail the close (a failing `ListActiveByRoom` is logged and the close still reports success; a failed LiveKit removal skips the `left_at` write, leaving the session active for the reconciliation pass to retry the disconnect + left_at pair), because the closed status is already authoritative. The `StartStream` open-room gate plus this post-commit re-check narrow, but do not close, the start-vs-close race: `ClaimActiveStream` carries no room-status condition, so a start slipping between the commit and the re-read can still leave a live ingress in a closed room — the close-reconciliation pass bounds that residual: it treats any active stream still attached to a closed room as an orphan and runs the full termination sequence (delete ingress -> end session -> release slot) on every tick while the room is closed and unexpired — enforced by `TestCloseRoom*`, `TestCloseRoomReportsSuccessWhenListActiveParticipantsFails` and `TestReconcileClosedRoomsEndsOrphanStream` (service suite) and `TestCloseRoom*`/`TestJoinAndRejoinAfterCloseReturn410` (handlers suite).
- Kicking is owner-only and idempotent: the target is disconnected in LiveKit (`RemoveParticipant`, an absent participant is a success) and marked `kicked = 1` with `left_at` set in one statement; an already-left target is an idempotent success; a kicked session cannot rejoin (`403 PARTICIPANT_KICKED`) and re-enters only through a fresh join with the invite token (new session) — enforced by `TestKick*`, `TestRejoinRoomRejectsKickedSession`, `TestJoinRoomAfterKickCreatesNewSession` (service suite), `TestKick*`, `TestRejoinKickedReturns403` (handlers suite) and `TestKick*`, `TestClearLeftAtIfCapacityRejectsKicked` (sqlite suite).

## Anti-Patterns

- **Clearing the active stream from more than one place without the others** — stream slot state is owned by `rooms.active_stream_session_id`; every transition must update it atomically with the stream session.
- **Terminating a stream outside `StreamService.EndActiveStream`** — deleting the ingress, ending the session, or clearing the slot in a handler, room service, or the webhook forks the lifecycle; call `EndActiveStream` (in-process) or `EndActiveStreamByIngress` (webhook).
- **Blocking the return path on the webhook** — the webhook must return 200 quickly; it performs no outbound LiveKit call (the ingress already ended) and cleanup errors are logged.
- **Relying on client state for authorization** — the UI hides owner controls, but the server re-checks ownership and broadcaster identity.
- **Optimistic chat without persistence reconciliation** — the `not_persisted` marker must be cleared only after a successful persist call.
