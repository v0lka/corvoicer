# Data Flow

## Context

The Go API manages access and shared state. LiveKit carries media, signaling and live messages. SQLite stores durable state. The flows below distinguish API acknowledgements from media events and background cleanup.

## HTTP Request Lifecycle

All requests pass through one middleware chain (`server/cmd/server/main.go`):

```
client ──► Metrics ──► RequestID ──► Recovery ──► Logger ──► CORS ──► RateLimit ──► http.ServeMux ──► handler ──► service ──► repository ──► SQLite
               │                        │           │          │           │
               │                        │           │          │           └ per-IP API limits except webhook, separate readiness bucket, 429 on exhaustion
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
   └─ constant-time comparison of all configured digests ──► {valid:true|false}

Browser ──POST /api/v1/rooms {owner_display_name, admin_token, name?, mode?}──► RoomHandler.CreateRoom
   ├─ validate display name, scan all configured key digests, validate room name and mode
   └─► RoomService.CreateRoom
         ├─ roomID = uuid v4, ownerSessionID = uuid v4, expiresAt = now + ROOM_DEFAULT_TTL
         ├─ inviteToken = InviteService.GenerateToken(roomID, expiresAt); hash = SHA-256
         ├─ INSERT rooms (name, mode, status 'open', invite_token_hash, owner_session_id, active_stream_session_id NULL)
         └─ INSERT participant_sessions (role owner, separate private session and public identity)
   ◄── 201 {name, mode, expires_at, room_id, invite_token, invite_url, owner_session_id, livekit_token, livekit_url}
```

The resulting room state is enforced by `TestCreateRoomInitialState` (service suite).

## Flow: Join / Rejoin

The SPA calls `POST /api/v1/rooms/preview` before joining. Preview and join share the same invite and room checks. Only join reserves capacity and creates a session. Create, join and rejoin include immutable name, mode and UTC expiry.

```
POST /api/v1/rooms/join {invite_token, display_name}
  ├─ InviteService.ValidateToken: decode, check expiry and signature, return roomID
  ├─ load room; require status = 'open' and now < expires_at
  ├─ CreateIfCapacity: BEGIN IMMEDIATE tx -> COUNT active participants (left_at IS NULL); count >= maxParticipants (16) -> rollback + 409 ROOM_FULL; else INSERT participant_sessions (role 'member') -> commit
  └─ if room.active_stream_session_id set, include active_stream {stream_session_id, state}
  ◄── {name, mode, expires_at, room_id, participant_session_id, livekit_token, livekit_url, role, muted_by_owner, active_stream?}

POST /api/v1/rooms/rejoin {participant_session_id}
  ├─ load participant, reject kicked session, require open unexpired room
  ├─ ClearLeftAtIfCapacity: BEGIN IMMEDIATE tx -> already active? idempotent success; else COUNT active participants (left_at IS NULL); count >= maxParticipants (16) -> rollback + 409 ROOM_FULL; else clear left_at -> commit
  └─ return the same session details, including display_name, with active_stream only for the authorized broadcaster
```

`TokenService.GenerateToken` uses the public participant ID as the LiveKit identity and issues a one-hour JWT. A restricted participant’s token includes mute metadata. The private session ID remains the API credential.

## Flow: Stream Start / Stop

`POST .../stream/delegation` serializes assignment commands with slot reservation. A revoke commits invalidation before calling LiveKit. Sync reads the resulting personal permissions without exposing the key.

```
POST /api/v1/rooms/{id}/stream/start {participant_session_id, version?}
  ├─ StreamService.StartWithVersion: verify current authority and version (mandatory for a delegate)
  ├─ require open room (410 ROOM_UNAVAILABLE) and valid lifetime (410 ROOM_EXPIRED)
  ├─ fast pre-check: room.active_stream_session_id == NULL (else 409 STREAM_SLOT_OCCUPIED)
  ├─ ClaimActiveStream: insert provisioning row atomically with conditional UPDATE for a free slot, current authority, version and active membership; a lost claim is classified by re-reading the room and participant (closed or expired → 410, departed, kicked or foreign → 403 NOT_OWNER, stale version or lost control → 409 BROADCAST_CHANGED, else 409 STREAM_SLOT_OCCUPIED)
  ├─ CreateWHIPIngress -> ingress_id, key, URL, identity "stream:<room_id>"
  │   failure -> reconcile matching room ingress before release, queue recovering on uncertainty
  ├─ finalize provisioning as starting with the Ingress ID
  │   failure -> retire known Ingress first, queue stopping if deletion fails
  ├─ recheck membership, grant, slot and room after insertion. Any doubt aborts start with cleanup and 409 BROADCASTER_GONE
  └─ whip_url = WHIP_BASE_URL if configured else ingress url
  ◄── {stream_session_id, whip_url, whip_bearer_token, ingress_id, ingress_participant_identity}

POST /api/v1/rooms/{id}/stream/stop {participant_session_id, stream_session_id}
  ├─ require the same broadcaster (else 403 NOT_BROADCASTER)
  ├─ require stream.room_id == {id} (else 404 STREAM_NOT_FOUND / ErrStreamNotActive)
  ├─ verify room availability, current authority and active membership (403 on denial)
  ├─ reject provisioning or recovering (500), ended or replaced sessions (404)
  └─ StreamService.EndActiveStream(stream):
        ├─ DeleteIngress(ingress_id), hold slot and retry on failure
        └─ on a detached bounded context (context.WithoutCancel + timeout):
              ├─ UPDATE stream_sessions SET ended_at=now, state='stopped'
              └─ ClearActiveStream(room_id, stream_session_id): UPDATE rooms SET active_stream_session_id = NULL WHERE room_id = ? AND active_stream_session_id = ?  (always attempted, even when streams.End fails)
```

## Flow: Leave and Automatic Stream Termination

The SPA disconnects voice and records a pending exit before awaiting stop or leave. Only the initial attempt includes a best-effort stop for the owner or verified delegate with a slot. After a temporary failure or reload, retry only leave. See [room recovery](../domains/rooms/README.md).

```
POST /api/v1/rooms/{id}/leave {participant_session_id}
  ├─ resolve the participant and room from the private session ID, set left_at = now
  ├─ invalidate assignment on owner or delegate exit. For either party with an active broadcast:
  │     └─ StreamEnder.EndActiveStream(stream) — RoomService delegates to StreamService:
  │           retire Ingress then end session and release matching slot
  └─ 200 {left:true}

LiveKit webhook POST /api/v1/webhook/livekit
  ├─ webhook.ReceiveWebhookEvent validates signature with LIVEKIT_API_KEY/SECRET
  ├─ ignore all events except ingress_ended
  ├─ match ingress participant identity prefix "stream:"
  ├─ StreamService.EndActiveStreamByIngress(ingress_id):
  │     lookup stream by ingress_id WHERE ended_at IS NULL (ErrStreamNotActive ignored)
  │     -> retire the key with DeleteIngress, retry failures in the background
  │     -> on a detached bounded context: end stream session (state 'stopped', ended_at) -> ClearActiveStream(room_id, stream_session_id) (always attempted, even when End fails)
  └─ always 200 (avoid LiveKit retries)
```

`StreamService.EndActiveStream` retires the Ingress before ending the row and conditionally releasing the slot. This includes `ingress_ended` because a WHIP key can outlive a publication. LiveKit success or typed NotFound confirms retirement. On failure retain the slot, record `stopping` and retry. Detached bounded calls survive caller cancellation.

Join metadata can reveal a reservation before OBS publishes. Source presence can move a waiting player to `LIVE`. Losing the source moves `LIVE` or `AWAITING_STREAM` to `FAILED`. Local reception and playback remain separate. Broadcaster-leave cleanup is enforced by `TestLeaveByBroadcasterEndsStreamAndClearsSlot` (service suite).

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
  │           retire Ingress before ending the row and clearing the matching slot, keep failed retirement pending
  │           (EndActiveStream failure is logged and the close continues)
  └─ for each active participant (owner included):
        ├─ LiveKit RoomServiceClient.RemoveParticipant(room_id, public_id)
        │     (list participants first; a participant LiveKit no longer knows is a no-op — idempotent removal)
        ├─ removal failed -> the participant is deliberately NOT marked left: the session stays active so
        │     the close-reconciliation pass retries the disconnect + left_at pair until the room expires
        │     (failure logged, close continues)
        └─ removal succeeded -> set participant.left_at = now (failure logged, close continues)
  ◄── 200 {closed:true}

every client (owner included) ──LiveKit removes the participant──► RoomEvent.Disconnected(reason=PARTICIPANT_REMOVED|ROOM_CLOSED)
   └─ reset stores and LiveKit params, show a neutral notice
      └─ diagnostic rejoin returning 410 ROOM_UNAVAILABLE identifies closure
```

The owner resets through the same removal callback as guests. After the status commit the conditional claim rejects new starts. A preparation reserved earlier must recheck the closed room before returning credentials. Participant reconciliation retries failed disconnects and writes, and the broadcast worker retries pending retirement. See [rooms](../domains/rooms/README.md).

## Flow: Kick Participant (owner)

```
POST /api/v1/rooms/{id}/participants/{public_id}/kick {participant_session_id}
  ├─ RoomHandler.KickParticipant: MISSING_ROOM_ID / MISSING_PARTICIPANT_ID / MISSING_REQUESTER_ID (400)
  ├─ RoomService.KickParticipant:
  │    ├─ room must exist (else 404 ROOM_NOT_FOUND); requester == room.owner_session_id (else 403 NOT_OWNER)
  │    ├─ self-kick / target in another room -> plain error (500 KICK_FAILED)
  │    ├─ target must exist (else 404 PARTICIPANT_NOT_FOUND)
  │    ├─ already left -> 200 {kicked:true} without further effects (idempotent)
  │    ├─ LiveKit RoomServiceClient.RemoveParticipant(room_id, public_id)
  │    │     (list participants first; a participant LiveKit no longer knows is a no-op; error -> 500 KICK_FAILED, no DB write)
  │    ├─ ParticipantRepository.Kick sets left_at and kicked together, invalidating a selected target’s assignment
  │    └─ initiate retirement if the kicked participant was broadcasting
  ◄── 200 {kicked:true}

kicked client ──LiveKit removes the participant──► RoomEvent.Disconnected(reason=PARTICIPANT_REMOVED)
   └─ reset stores and LiveKit params, show a neutral notice
      └─ diagnostic rejoin returning 403 PARTICIPANT_KICKED identifies removal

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
              │     ├─ 200 -> new LiveKit params -> reconnect, wait up to 10 seconds for transport confirmation
              │     ├─ transport failure / 429 / 5xx -> wait 1s then 2s, up to 3 attempts, then manual retry or forget
              │     ├─ 409 ROOM_FULL -> manual retry or forget
              │     └─ terminal 400/403/404/410 -> clear session, show error
              └─ explicit leave / handleRemoved / unmount cancels the pending loop
```

Experiment evidence and the `Disconnected(reason)` table live in `specs/contracts/livekit.md` ("Reconnect and token expiry"); pinned by `web/src/hooks/__tests__/useLiveKitRoom.test.tsx`, `web/src/hooks/__tests__/useSessionActions.test.tsx` and `web/src/App.test.tsx` (web suite).

## Flow: Cinema

1. Cinema clients send `sync` on entry and after reconnection. During a session they poll the existing API origin and submit versioned changes to the same route.
2. The Cinema repository opens an immediate transaction. The service checks mode, membership, room lifetime, ownership where required and current revision. It resolves deadlines and host departure independently of ingress.
3. SQLite retains the private state. Each caller gets their own filtered [Cinema view](../domains/cinema.md). A late response cannot rewind a newer state. Reactions use a separate ephemeral LiveKit topic.
4. On finish, persist the phase and invalidate any assignment in one transaction. Mark any held slot for retirement, including an owner’s source. After commit, attempt cleanup and keep the worker responsible for retries.

## Flow: Chat

```
Send:
  ChatPanel -> onSend -> useChatActions.sendChat
    1. useChatActions generates one UUID. useChat.sendMessage adds an optimistic row.
    2. LiveKit text stream corvoicer.chat.v2 carries client_message_id, tts and optional reply_to and mention_id
    3. In parallel POST /api/v1/rooms/{id}/messages {participant_session_id, client_message_id, text, reply_to?, mention_id?}
         -> INSERT chat_messages (UNIQUE(room_id, client_message_id)); enforce max 5000 per room by deleting oldest
         -> 201 {message_id, persisted_at}
    4. chatStore.patch applies message_id and maps persisted_at to created_at. Retry only the failed operation.

History:
  First page: useChat.loadHistory -> POST /api/v1/rooms/{id}/chat {participant_session_id, action:history, limit:100}
    -> newest first by immutable sequence (default/max limit 100)
    -> chatStore.loadMessages merges confirmed rows in ascending sequence order
    -> hasMoreHistory = more
  Older pages (client-side paging, same server contract):
     ChatPanel near-top scroll -> useChat.loadOlder (guarded: no in-flight page, hasMoreHistory=true)
     -> POST /api/v1/rooms/{id}/chat {participant_session_id, action:history, limit:100, before:<oldest persisted message_id>}
     -> chatStore.prependMessages merges pages by author and client ID or confirmed server ID
        and updates hasMoreHistory
     -> ChatPanel shifts scrollTop by the scrollHeight delta (scroll anchor, no visual jump)
     -> more=false stops paging
  New messages: autoscroll only while the reader is at (or near) the bottom edge
```

Clients request changes on coalesced LiveKit hints and periodic polls scaled to room size. Only authenticated server responses update stored rows. Search and context appear in a dialog without moving the history scroll position.

Incoming chat messages are stored keyed by sender and `client_message_id` and stay real-time even when persistence fails (`not_persisted` marker). Persistence rules are enforced by `TestSendMessage*` and `TestChatMessageUniquePerRoom`.

## Media Paths

```
Video:  OBS (WHIP) ──► LiveKit Ingress (port 7985) ──► LiveKit Room (participant "stream:<room_id>") ──► viewers
Voice:  participant mic track ──► LiveKit Room ──► other participants
Chat:   participant ──► LiveKit text stream ──► other participants (local speech per listener settings)
History: participant ──► Control API ──► SQLite
```

## Invariants

- A room has at most one active stream: `rooms.active_stream_session_id` is claimed atomically by `StartWithVersion` (`ClaimActiveStream`) and cleared only when held by the ending stream (`ClearActiveStream`) — always through `StreamService` (`EndActiveStream` for `StopStream` and `LeaveRoom`, `EndActiveStreamByIngress` for the `ingress_ended` webhook) — slot exclusivity enforced by `TestStartStreamRejectsOccupiedSlot` and `TestStartStreamConcurrentSingleWinner` (service suite), conditional release by `TestClearActiveStreamOnlyReleasesOwningStream` (sqlite suite), slot release by `TestStopStreamEndsSessionAndFreesSlot` and `TestLeaveByBroadcasterEndsStreamAndClearsSlot` (service suite).
- Retirement triggers include stop, delegation revocation, departure, kick, room closure, expiry, film finish with either broadcaster and the webhook.
- Setup uses bounded, detached compensation. Failed creation requires a room-scoped Ingress check before release. A finalization failure first retires the Ingress. After insertion the service rechecks membership and authority. Any failure aborts delivery and starts teardown. See `TestStartStreamFailsClosedWhenBroadcasterCheckFails` and `TestDelegation`.
- `StopStream` rejects a stream session whose `room_id` differs from the path room with `ErrStreamNotActive` (no side effects) — enforced by `TestStopStreamRejectsForeignRoom` (service suite).
- The current authorized broadcaster must be active in the open, unexpired room. The [assignment matrix](../domains/streaming/README.md) defines the transitions.
- The `stream:<room_id>` participant identity is the single client-side signal for stream liveness.
- The webhook returns `200`. Verification failures and unsupported events affect diagnostics only.
- The sender sees independent LiveKit and persistence outcomes. A storage failure leaves the live row visible with a retry action.
- Chat history paging is client-side over the authenticated `history` command: `loadOlder` is guarded against parallel and exhausted requests (`hasMoreHistory=false`), prepended pages are deduped by `message_id`/`client_message_id`, and the scroll position is anchored by the `scrollHeight` delta — enforced by `chatStore.test.ts`, `useChat.test.tsx` and `ChatPanel.test.tsx` (web suite).
- The active-participant count is computed as `COUNT(*) WHERE room_id=? AND left_at IS NULL`; a room accepts at most 16 active participants, and the count check plus the insert/reactivation are atomic: `CreateIfCapacity` (join) and `ClearLeftAtIfCapacity` (rejoin) each run one `BEGIN IMMEDIATE` transaction, so concurrent joins and rejoins never exceed the cap — enforced by `TestJoinRoomRejectsFullRoom`, `TestRejoinRoomRejectsFullRoom` (service suite), `TestCreateIfCapacityConcurrentLimit`, `TestCreateIfCapacityEnforcesSixteen`, `TestClearLeftAtIfCapacityEnforcesCap` and `TestClearLeftAtIfCapacityConcurrentLimit` (sqlite suite).
- Leaving sets `left_at`; rejoining clears it only when the room has a free active slot (already-active rejoin is idempotent); room status and expiry gate admission and reactivation, while exit needs only the session — enforced by `TestJoinRoomRejectsClosedRoom`, `TestJoinRoomRejectsExpiredRoom`, `TestRejoinRoomRejectsClosedAndExpired`, `TestRejoinRoomRejectsFullRoom`, `TestRejoinRoomReactivatesBelowCapacity` and `TestRejoinRoomIsIdempotentWhenAlreadyActiveAtCap` (service suite).
- Close commits `closed` before remote effects. Failed LiveKit removal skips the corresponding `left_at` write. The close remains successful and idempotent. A separate reconciliation pass handles remaining participants and streams. See `TestCloseRoomReportsSuccessWhenListActiveParticipantsFails` and `TestReconcileClosedRoomsEndsOrphanStream`.
- Kicking is owner-only and idempotent: the target is disconnected in LiveKit (`RemoveParticipant`, an absent participant is a success) and marked `kicked = 1` with `left_at` set in one statement; an already-left target is an idempotent success; a kicked session cannot rejoin (`403 PARTICIPANT_KICKED`) and re-enters only through a fresh join with the invite token (new session) — enforced by `TestKick*`, `TestRejoinRoomRejectsKickedSession`, `TestJoinRoomAfterKickCreatesNewSession` (service suite), `TestKick*`, `TestRejoinKickedReturns403` (handlers suite) and `TestKick*`, `TestClearLeftAtIfCapacityRejectsKicked` (sqlite suite).

## Anti-Patterns

- **Independent slot writes** — claim and insert together. On retirement end the stream and clear only the matching room reservation. The cleanup worker handles a failed release.
- **Terminating a stream outside `StreamService.EndActiveStream`** — deleting the ingress, ending the session, or clearing the slot in a handler, room service, or the webhook forks the lifecycle; call `EndActiveStream` (in-process) or `EndActiveStreamByIngress` (webhook).
- **Releasing the slot after an unconfirmed retirement** — a reusable WHIP key could reconnect and compete with a new source.
- **Relying on client state for authorization** — the UI hides owner controls, but the server re-checks ownership and broadcaster identity.
- **Optimistic chat without reconciliation** — confirm persistence through a receipt or matching server row. Order confirmed messages by `sequence` and apply later changes by `revision`.
