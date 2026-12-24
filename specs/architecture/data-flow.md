# Data Flow

## Context

Corvoicer has one HTTP control plane (the Go API) and two real-time planes (LiveKit for media/signaling/chat transport, SQLite for persistence). Understanding which data travels on which path is required to change any endpoint without breaking the stream slot, chat delivery, or the live participant list.

## HTTP Request Lifecycle

All requests pass through one middleware chain (`server/cmd/server/main.go`):

```
client ──► Recovery ──► Logger ──► CORS ──► http.ServeMux ──► handler ──► service ──► repository ──► SQLite
              │           │          │                            │
              │           └ logs method,path,status,duration_ms,remote
              └── CORS: Allow-Origin *, methods GET,POST,OPTIONS; short-circuits OPTIONS with 204
```

- `Recovery` is outermost: a handler panic is logged with stack and returns `500 {"error":{"code":"INTERNAL_ERROR",...}}` — enforced by `TestRecoveryReturnsJSONErrorEnvelope` (middleware suite).
- `CORS` sets the allow headers and answers preflight `OPTIONS` with `204 No Content` — enforced by `TestCORSHeaders` / `TestCORSPreflightShortCircuits` (middleware suite).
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
  ├─ COUNT active participants (left_at IS NULL) < maxParticipants (16)
  ├─ INSERT participant_sessions (role 'member')
  └─ if room.active_stream_session_id set, include active_stream {stream_session_id, state}
  ◄── {room_id, participant_session_id, livekit_token, livekit_url, role, muted_by_owner, active_stream?}

POST /api/v1/rooms/rejoin {participant_session_id}
  ├─ load participant; load room; require 'open' and not expired
  ├─ clear left_at (participant becomes active)
  └─ include active_stream only when this participant is the broadcaster
```

`livekit_token` is minted after the service call by `TokenService.GenerateToken` (1-hour validity). The gates are enforced by `TestJoinRoomRejects*` and `TestRejoinRoomRejectsClosedAndExpired` (service suite).

## Flow: Stream Start / Stop

```
POST /api/v1/rooms/{id}/stream/start {participant_session_id}
  ├─ StreamService.StartStream: require requester == room.owner_session_id (else 403 NOT_OWNER)
  ├─ require room.active_stream_session_id == NULL (else 409 STREAM_SLOT_OCCUPIED)
  ├─ IngressService.CreateWHIPIngress(roomID) -> ingress_id, stream_key, url, identity "stream:<room_id>"
  ├─ INSERT stream_sessions (state 'starting', ingress_id, ingress_participant_identity)
  ├─ UPDATE rooms SET active_stream_session_id = stream_id   (rollback: delete ingress + end stream)
  └─ whip_url = WHIP_BASE_URL if configured else ingress url
  ◄── {stream_session_id, whip_url, whip_bearer_token, ingress_id, ingress_participant_identity}

POST /api/v1/rooms/{id}/stream/stop {participant_session_id, stream_session_id}
  ├─ require stream.participant_session_id == requester (else 403 NOT_BROADCASTER)
  ├─ IngressService.DeleteIngress(ingress_id)  (log and continue on failure)
  ├─ UPDATE stream_sessions SET ended_at=now, state='stopped'
  └─ UPDATE rooms SET active_stream_session_id = NULL
```

## Flow: Leave and Automatic Stream Termination

```
POST /api/v1/rooms/{id}/leave {participant_session_id}
  ├─ set participant.left_at = now
  ├─ load room; if active stream broadcaster == leaving participant:
  │     ├─ delete LiveKit ingress (log failures)
  │     ├─ end stream session (state 'stopped', ended_at)
  │     └─ clear rooms.active_stream_session_id
  └─ 200 {left:true}

LiveKit webhook POST /api/v1/webhook/livekit
  ├─ webhook.ReceiveWebhookEvent validates signature with LIVEKIT_API_KEY/SECRET
  ├─ ignore all events except ingress_ended
  ├─ match ingress participant identity prefix "stream:"
  ├─ lookup stream by ingress_id WHERE ended_at IS NULL (ErrStreamNotActive ignored)
  ├─ end stream session + clear rooms.active_stream_session_id
  └─ always 200 (avoid LiveKit retries)
```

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

- A room has at most one active stream: `rooms.active_stream_session_id` is set only by `StartStream` and cleared by `StopStream`, `LeaveRoom` (broadcaster), or the `ingress_ended` webhook — slot exclusivity enforced by `TestStartStreamRejectsOccupiedSlot`, slot release by `TestStopStreamEndsSessionAndFreesSlot` and `TestLeaveByBroadcasterEndsStreamAndClearsSlot` (service suite).
- Only the room owner can start a stream; only the stream's broadcaster can stop it — enforced by `TestStartStreamRequiresOwner` and `TestStopStreamRequiresBroadcaster` (service suite).
- The `stream:<room_id>` participant identity is the single client-side signal for stream liveness.
- The webhook always responds `200`; invalid signatures and unknown events are ignored without side effects.
- Chat delivery is real-time via LiveKit; persistence via the Control API is best-effort and surfaced as `not_persisted` in the UI.
- The active-participant count is computed as `COUNT(*) WHERE room_id=? AND left_at IS NULL`.
- Leaving sets `left_at`; rejoining clears it; the room status and expiry gate both — enforced by `TestJoinRoomRejectsClosedRoom`, `TestJoinRoomRejectsExpiredRoom`, `TestRejoinRoomRejectsClosedAndExpired` (service suite).

## Anti-Patterns

- **Clearing the active stream from more than one place without the others** — stream slot state is owned by `rooms.active_stream_session_id`; every transition must update it atomically with the stream session.
- **Blocking the return path on the webhook** — the webhook must return 200 quickly; cleanup errors are logged.
- **Relying on client state for authorization** — the UI hides owner controls, but the server re-checks ownership and broadcaster identity.
- **Optimistic chat without persistence reconciliation** — the `not_persisted` marker must be cleared only after a successful persist call.
