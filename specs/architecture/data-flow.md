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
  ├─ fast pre-check: room.active_stream_session_id == NULL (else 409 STREAM_SLOT_OCCUPIED)
  ├─ stream_id = uuid; ClaimActiveStream: UPDATE rooms SET active_stream_session_id = ? WHERE room_id = ? AND active_stream_session_id IS NULL (0 rows -> 409 STREAM_SLOT_OCCUPIED)
  ├─ IngressService.CreateWHIPIngress(roomID) -> ingress_id, stream_key, url, identity "stream:<room_id>"   (failure: ClearActiveStream on a detached bounded context)
  ├─ INSERT stream_sessions (state 'starting', ingress_id, ingress_participant_identity)   (failure: delete ingress + ClearActiveStream, both on a detached bounded context)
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

The termination sequence (delete ingress -> end session -> clear slot) exists only in `StreamService` (`EndActiveStream` / `endStream`); `StopStream`, `LeaveRoom` (through the `StreamEnder` interface) and the webhook (through `EndActiveStreamByIngress`, which skips the outbound `DeleteIngress`) all call it — enforced by `TestEndActiveStreamRunsDeleteEndClearInOrder`, `TestStopStreamRunsDeleteEndClearInOrder`, `TestEndActiveStreamByIngressEndsStream`, `TestEndActiveStreamReleasesSlotEvenWhenEndFails`, `TestEndActiveStreamPersistenceSurvivesCancelledCallerContext` and `TestLeaveByBroadcasterDelegatesToStreamEnder` (service suite).

Client-side, `useLiveKitRoom` maps the `stream:<room_id>` participant appearing to `LIVE` and disconnecting to `FAILED` (unless `STOPPING`). Broadcaster-leave cleanup is enforced by `TestLeaveByBroadcasterEndsStreamAndClearsSlot` (service suite).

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
  useChat.loadHistory -> GET /api/v1/rooms/{id}/messages[?limit=&before=]
     -> messages returned ORDER BY created_at DESC (default/max limit 100)
     -> chatStore.loadMessages reverses to chronological order
```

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
- Stream start compensations (release the claimed slot on ingress creation failure; delete the ingress and release the slot on stream-row insert failure) run on a detached bounded context, so a cancelled request context cannot leak the slot — enforced by `TestStartStreamIngressFailureReleasesSlot`, `TestStartStreamRowFailureDeletesIngressAndReleasesSlot`, `TestStartStreamIngressFailureReleasesSlotOnDetachedContext` and `TestStartStreamRowFailureCompensatesOnDetachedContext` (service suite).
- `StopStream` rejects a stream session whose `room_id` differs from the path room with `ErrStreamNotActive` (no side effects) — enforced by `TestStopStreamRejectsForeignRoom` (service suite).
- Only the room owner can start a stream; only the stream's broadcaster can stop it — enforced by `TestStartStreamRequiresOwner` and `TestStopStreamRequiresBroadcaster` (service suite).
- The `stream:<room_id>` participant identity is the single client-side signal for stream liveness.
- The webhook always responds `200`; invalid signatures and unknown events are ignored without side effects.
- Chat delivery is real-time via LiveKit; persistence via the Control API is best-effort and surfaced as `not_persisted` in the UI.
- The active-participant count is computed as `COUNT(*) WHERE room_id=? AND left_at IS NULL`; a room accepts at most 16 active participants, and the count check plus the insert/reactivation are atomic: `CreateIfCapacity` (join) and `ClearLeftAtIfCapacity` (rejoin) each run one `BEGIN IMMEDIATE` transaction, so concurrent joins and rejoins never exceed the cap — enforced by `TestJoinRoomRejectsFullRoom`, `TestRejoinRoomRejectsFullRoom` (service suite), `TestCreateIfCapacityConcurrentLimit`, `TestCreateIfCapacityEnforcesSixteen`, `TestClearLeftAtIfCapacityEnforcesCap` and `TestClearLeftAtIfCapacityConcurrentLimit` (sqlite suite).
- Leaving sets `left_at`; rejoining clears it only when the room has a free active slot (already-active rejoin is idempotent); the room status and expiry gate both — enforced by `TestJoinRoomRejectsClosedRoom`, `TestJoinRoomRejectsExpiredRoom`, `TestRejoinRoomRejectsClosedAndExpired`, `TestRejoinRoomRejectsFullRoom`, `TestRejoinRoomReactivatesBelowCapacity` and `TestRejoinRoomIsIdempotentWhenAlreadyActiveAtCap` (service suite).

## Anti-Patterns

- **Clearing the active stream from more than one place without the others** — stream slot state is owned by `rooms.active_stream_session_id`; every transition must update it atomically with the stream session.
- **Terminating a stream outside `StreamService.EndActiveStream`** — deleting the ingress, ending the session, or clearing the slot in a handler, room service, or the webhook forks the lifecycle; call `EndActiveStream` (in-process) or `EndActiveStreamByIngress` (webhook).
- **Blocking the return path on the webhook** — the webhook must return 200 quickly; it performs no outbound LiveKit call (the ingress already ended) and cleanup errors are logged.
- **Relying on client state for authorization** — the UI hides owner controls, but the server re-checks ownership and broadcaster identity.
- **Optimistic chat without persistence reconciliation** — the `not_persisted` marker must be cleared only after a successful persist call.
