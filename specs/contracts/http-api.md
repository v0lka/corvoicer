# Contract: Browser Clients <-> Control API (HTTP)

## Boundary Rule

The SPA calls the Control API through `web/src/services/api.ts`. Application endpoints under `/api/v1` accept snake_case JSON, reject unknown fields and limit JSON bodies to 64 KiB. Handler errors have the form `{"error":{"code":"<STABLE_CODE>","message":"<text>"}}`. The signed LiveKit webhook has a separate payload limit and acknowledgement. Health, metrics and embedded assets have their own response formats.

## Interfaces

| Interface | Package | Consumed By | Purpose |
| --- | --- | --- | --- |
| `POST /api/v1/auth/validate-admin-token` | `handlers.RoomHandler.ValidateAdminToken` | SPA (`validateAdminToken`) | Unlock room creation in the UI |
| `POST /api/v1/rooms` | `handlers.RoomHandler.CreateRoom` | SPA (`createRoom`) | Create a room (admin-token gated) |
| `POST /api/v1/rooms/preview` | `handlers.RoomHandler.PreviewRoom` | SPA (`previewRoom`) | Read-only invitation check |
| `POST /api/v1/rooms/join` | `handlers.RoomHandler.JoinRoom` | SPA (`joinRoom`) | Join by invite token |
| `POST /api/v1/rooms/rejoin` | `handlers.RoomHandler.RejoinRoom` | SPA (`rejoinRoom`) | Reconnect an existing participant session |
| `GET /api/v1/rooms/{room_id}` | `handlers.RoomHandler.GetRoom` | SPA (`streamSlot`) / public | Room metadata including the `active_stream` reservation flag |
| `POST /api/v1/rooms/{room_id}/leave` | `handlers.RoomHandler.LeaveRoom` | SPA (`leaveRoom`) | Leave a room |
| `POST /api/v1/rooms/{room_id}/cinema` | `handlers.Cinema` | SPA (`cinema`) | Active Cinema participants, owner-only management |
| `POST /api/v1/rooms/{room_id}/close` | `handlers.RoomHandler.CloseRoom` | SPA (`closeRoom`) | Owner closes the room for everyone (idempotent) |
| `POST /api/v1/rooms/{room_id}/participants/{public_id}/mute` | `handlers.RoomHandler.MuteParticipant` | SPA (`muteParticipant`) | Owner mute/unmute |
| `POST /api/v1/rooms/{room_id}/participants/{public_id}/kick` | `handlers.RoomHandler.KickParticipant` | SPA (`kickParticipant`) | Owner kicks a participant (idempotent) |
| `POST /api/v1/rooms/{room_id}/stream/delegation` | `handlers.StreamHandler.Delegation` | SPA (`delegation`) | Active membership, public target, versioned authorization |
| `POST /api/v1/rooms/{room_id}/stream/start` | `handlers.StreamHandler.StartStream` | SPA (`startStream`) | Reserve slot + create WHIP ingress |
| `POST /api/v1/rooms/{room_id}/stream/stop` | `handlers.StreamHandler.StopStream` | SPA (`stopStream`) | Stop the active stream |
| `POST /api/v1/rooms/{room_id}/messages` | `handlers.MessageHandler.SendMessage` | SPA (`sendChatMessage`) | Persist a chat message |
| `POST /api/v1/rooms/{room_id}/chat` | `handlers.MessageHandler.Chat` | SPA (`chat`, `getChatHistory`) | Member chat commands |
| `GET /api/v1/rooms/{room_id}/messages` | retired | old clients | 410, reload |
| `POST /api/v1/webhook/livekit` | `main.livekitWebhook` | LiveKit Server | Ingress lifecycle events |
| `GET /health` | anonymous handler | ops / probes | Health check (liveness: static `{"status":"ok"}`) |
| `GET /health/ready` | `main.healthReady` | ops / probes | Readiness check (SQLite ping + LiveKit API reachability) |
| `GET /metrics` | `metrics.Handler` | ops / Prometheus scrape | Prometheus exposition of the default registry (not JSON) |
| `GET /` | `main.spaHandler` | browsers | Embedded SPA assets (not JSON) |

### Request / Response Details

The tables name the Go request and response types. [Wire shapes](web-server.md#wire-shapes) lists the exact pairs covered by `TestWireTypesMatchTS`. Some requests are built inline in `web/src/services/api.ts`.

| Endpoint | Request struct | Response struct |
| --- | --- | --- |
| `GET /health` | — | `{"status":"ok"}` |
| `GET /health/ready` | — | `200` `readinessResponse`: `{"status":"ok","checks":{"database":"ok","livekit":"ok"}}`; `503` `{"status":"unavailable","checks":{"database":"ok"\|"unavailable","livekit":"ok"\|"unavailable"}}` |
| `GET /metrics` | — | `200` Prometheus text exposition (not JSON): `corvoicer_*` metrics plus `go_`/`process_` |
| `POST /api/v1/auth/validate-admin-token` | `validateAdminTokenRequest` | `validateAdminTokenResponse` |
| `POST /api/v1/rooms` | `createRoomRequest` | `createRoomResponse` (`201`) |
| `POST /api/v1/rooms/preview` | `{invite_token}` | `service.RoomPreview` |
| `POST /api/v1/rooms/join` | `joinRoomRequest` | `joinRoomResponse` |
| `POST /api/v1/rooms/rejoin` | `rejoinRoomRequest` | `rejoinRoomResponse` |
| `GET /api/v1/rooms/{room_id}` | — | `service.RoomInfo` |
| `POST /api/v1/rooms/{room_id}/leave` | `leaveRoomRequest` | `leaveRoomResponse` |
| `POST /api/v1/rooms/{room_id}/cinema` | `service.CinemaCommand` | `service.CinemaView` (200, no-store) |
| `POST /api/v1/rooms/{room_id}/close` | `closeRoomRequest` | `closeRoomResponse` |
| `POST .../participants/{public_id}/mute` | `muteParticipantRequest` | `muteResponse` |
| `POST .../participants/{public_id}/kick` | `kickParticipantRequest` | `kickResponse` |
| `POST .../stream/delegation` | `service.DelegationCommand` | `service.DelegationView` |
| `POST .../stream/start` | `startStreamRequest` | `service.StartStreamResult` |
| `POST .../stream/stop` | `stopStreamRequest` | `stopStreamResponse` |
| `POST .../messages` | `sendMessageRequest` | `service.SendMessageResult` (`201`) |
| `POST .../chat` | `domain.ChatCommand` | `domain.ChatPage` |
| `GET .../messages` | — | `410 UPDATE_REQUIRED` |
| `POST /api/v1/webhook/livekit` | LiveKit webhook payload | `200` (empty body) |
| `GET /` | — | embedded SPA assets |

Validation and error codes per endpoint:

- `POST /api/v1/auth/validate-admin-token` checks the same key list as creation. A decoded request returns `200 {"valid":true}` or `200 {"valid":false}`. Creation independently validates the supplied key.
- Create accepts optional `name` (trimmed, at most 80 Unicode code points, no NUL) and `mode` (omitted defaults to `stream`, explicit values are `stream` and `cinema`, `null` is invalid). Invalid values return `400 INVALID_ROOM_NAME` or `400 INVALID_ROOM_MODE`. Both fields are immutable. Create, join and rejoin return `name`, `mode` and `expires_at` (UTC RFC3339).
- `POST /api/v1/rooms/{room_id}/cinema` takes `participant_session_id` and `action`. Both IDs are UUIDs. Use `sync` to read. All other commands require the current `version`. Owner commands are `title` and `collect` (film in `value`), `countdown` (optional `confirm`), `cancel`, `later`, `break` (optional reason in `value`), `extend` (both require `minutes`), `return`, `finish`, `poll` (question in `value` plus `options`), `close_poll` and `decide` (one-based `choice`). Participants can send `status` or `issue` in `value`, `request`, `withdraw` and `vote` with `choice`. See [Cinema](../domains/cinema.md) for phase and visibility rules.
- Cinema errors include `400 INVALID_REQUEST` or `INVALID_CINEMA_ACTION`, `403 CINEMA_ACCESS` or `NOT_OWNER`, `409 CINEMA_MODE`, `CINEMA_VERSION`, `CINEMA_PHASE` or `CINEMA_PENDING`, `410 ROOM_UNAVAILABLE`, `413 PAYLOAD_TOO_LARGE`, `429 RATE_LIMITED` and `500 CINEMA_FAILED`.
- `POST /api/v1/rooms/preview` takes the raw invitation in the JSON body (1–512 bytes). The general IP limit applies. Success is `200` with exactly `name`, `mode`, `participant_count`, `capacity` and `active_stream` (boolean, slot allocated including setup). All responses from the handler use `Cache-Control: no-store`. No seat or session is allocated. Errors include `400 INVALID_TOKEN` for invalid length, `401 INVALID_TOKEN` for unverifiable or expired invitations or a missing room, `410 ROOM_UNAVAILABLE` for a closed or expired room, `429 RATE_LIMITED`, `500 PREVIEW_FAILED`.
- `POST /api/v1/rooms` requires a trimmed `owner_display_name` of 1–50 Unicode code points (`400 INVALID_DISPLAY_NAME`) and a valid `admin_token` (`403 INVALID_ADMIN_TOKEN`). Success returns the room details, `room_id`, `invite_token`, `invite_url`, `owner_session_id`, `livekit_token` and `livekit_url`. Server errors are `500 CREATE_ROOM_FAILED` and `500 TOKEN_GENERATION_FAILED`.
- `POST /api/v1/rooms/join` validates trimmed `display_name` (1–50 Unicode code points) and `invite_token`. Errors include `400 INVALID_DISPLAY_NAME`, `400 MISSING_TOKEN`, `401 INVALID_TOKEN`, `410 ROOM_UNAVAILABLE`, `409 ROOM_FULL`, `500 JOIN_FAILED` and `500 TOKEN_GENERATION_FAILED`. Fresh members receive `muted_by_owner: false`. If a reserved stream can be loaded, `active_stream` contains `stream_session_id` and `state`. It confers no authority to broadcast.
- `POST /api/v1/rooms/rejoin`: `400 MISSING_SESSION_ID`; `404 PARTICIPANT_NOT_FOUND`, `404 ROOM_NOT_FOUND`, `403 PARTICIPANT_KICKED`, `410 ROOM_UNAVAILABLE`, `410 ROOM_EXPIRED`, `409 ROOM_FULL`, `500 REJOIN_FAILED`, `500 TOKEN_GENERATION_FAILED`. `active_stream` is present only when the rejoining participant is the active broadcaster. A kicked session (`kicked = 1`) is rejected with `403 PARTICIPANT_KICKED`; re-entry requires a fresh join with the invite token, which creates a new participant session.
- `GET /api/v1/rooms/{room_id}` is public. It returns `room_id`, `status`, `participant_count` and a boolean `active_stream` indicating reservation, even during setup or cleanup. Errors are `400 MISSING_ROOM_ID`, `404 ROOM_NOT_FOUND` and `500 GET_ROOM_FAILED`.
- `POST /api/v1/rooms/{room_id}/leave` resolves the room from `participant_session_id` in the body. The handler ignores the path ID. A successful `{"left":true}` acknowledges departure. An owner or broadcaster exit can leave source retirement pending. Errors are `400 MISSING_SESSION_ID`, `404 PARTICIPANT_NOT_FOUND` and `500 LEAVE_FAILED`.
- `POST /api/v1/rooms/{room_id}/close` checks the owner session and commits `closed` before attempting stream retirement and LiveKit removals. Failed removals leave `left_at` unset for [reconciliation](../domains/rooms/README.md). A closed room rejects new reservations. Repeating close returns `200 {"closed":true}` without repeating cleanup. Errors are `400 MISSING_ROOM_ID`, `400 MISSING_SESSION_ID`, `403 NOT_OWNER`, `404 ROOM_NOT_FOUND` and `500 CLOSE_ROOM_FAILED`.
- `POST .../participants/{public_id}/mute`: `400 MISSING_ROOM_ID`, `400 MISSING_PARTICIPANT_ID`, `400 MISSING_REQUESTER_ID`, `403 NOT_OWNER`, `404 ROOM_NOT_FOUND`, `404 PARTICIPANT_NOT_FOUND`, `500 MUTE_FAILED`.
- `POST .../participants/{public_id}/kick`: `400 MISSING_ROOM_ID`, `400 MISSING_PARTICIPANT_ID`, `400 MISSING_REQUESTER_ID`, `403 NOT_OWNER`, `404 ROOM_NOT_FOUND`, `404 PARTICIPANT_NOT_FOUND`, `500 KICK_FAILED`. Owner-only and idempotent: `RoomService.KickParticipant` checks ownership, rejects a self-kick or a target in another room as a plain error (`500 KICK_FAILED`), treats an already-left target as an idempotent success, then disconnects the target in LiveKit (`RemoveParticipant`, an absent participant is a success) and marks the session kicked with `left_at` set in one statement. A kicked session is rejected on rejoin (`403 PARTICIPANT_KICKED`).
- `POST .../stream/delegation` requires `participant_session_id` for an active session in the open, unexpired path room. `action` is `sync` (any participant), `offer` (owner, free slot, active member’s public `target_id`), `accept` or `decline` (pending target), or `revoke` (owner, pending or accepted). Send the current integer `version` on changes, including zero. Only offers carry `target_id`. Room, session and target IDs each have a 64-byte limit here. Negative versions are invalid.
  - `200` returns `state` (owner, pending, accepted, revoking), `version`, `target_id`, `target_name`, `selected`, `can_broadcast`, `occupied` and `own_stream_id` (empty unless authorized for the reserved slot). No private session or key. A revoking snapshot means rights have been removed and the slot is awaiting cleanup. Sync until owner control returns.
  - Errors include `400 BROADCAST_ACTION`, `403 BROADCAST_ACCESS`, `409 BROADCAST_CHANGED`, `409 STREAM_SLOT_OCCUPIED`, `410 ROOM_UNAVAILABLE` and `500 BROADCAST_FAILED`. Both delegation and start use `Cache-Control: no-store`.
- `POST .../stream/start` requires `participant_session_id` and current assignment `version` (optional for the default owner for compatibility). Accepted delegate only while assigned. A pending or revoked grant cannot start. Check room, participant, version and slot again after setup. An inconclusive recheck aborts without returning a key. Errors include `400 MISSING_SESSION_ID`, `403 NOT_OWNER` (no broadcast authority), `410 ROOM_UNAVAILABLE`, `410 ROOM_EXPIRED`, `409 BROADCAST_CHANGED`, `409 STREAM_SLOT_OCCUPIED`, `409 BROADCASTER_GONE`, `404 ROOM_NOT_FOUND` and `500 START_STREAM_FAILED`.
- `POST .../stream/stop` requires `participant_session_id` and `stream_session_id` (`400 MISSING_FIELDS`). Check the broadcaster, active membership and authority (`403 NOT_BROADCASTER`), path room and current slot (`404 STREAM_NOT_FOUND`). An unresolved preparation or failed retirement can return `500 STOP_STREAM_FAILED`. On `{"stopped":true}` the broadcast assignment remains in effect.
- `POST .../messages` requires `participant_session_id` and `client_message_id` (`400 MISSING_FIELDS`), and nonblank `text` of at most 2000 code points (`400 INVALID_MESSAGE`). An absent, departed, kicked or cross-room sender gets `404 PARTICIPANT_NOT_FOUND`. An exact retry returns the original `201` receipt with `message_id` and `persisted_at`. Reusing an ID with a different author, text or references, or after editing or deletion of the retained row, returns `409 MESSAGE_ID_CONFLICT`. Storage failures return `500 SEND_FAILED`.
- `GET .../messages` always returns `410 UPDATE_REQUIRED`. The room summary returns only `room_id`, `status`, `active_stream` (a boolean reservation flag) and `participant_count`; it never exposes the broadcaster's session ID. Mute and kick use the target's independent LiveKit `public_id` in the URL. The requester still authenticates with the private session ID in the body.
- `POST .../messages` accepts optional `reply_to` (server message ID) and `mention_id` (public participant ID) in the same room. Invalid references or a closed or expired room fail with `403 CHAT_ACCESS`. A retry must match both references and the original, unmodified text.
- `POST .../chat` replies with `Cache-Control: no-store`. Send `participant_session_id` and `action` in JSON. Membership must be active in that open, unexpired room. Each stored item includes its immutable room-local integer `sequence`, independent of later revisions. The response carries `messages`, `revision`, `more` and `pin` (nullable). Each message has `message_id`, `client_message_id`, `author_id` (public), `display_name`, `text`, UTC `created_at`, `revision`, `edited`, `deleted`, `mention_id`, `reply_to`, spoiler-safe `quote` and `reactions` with `emoji`, `count` and `mine`.
  - `history` and `search` use `limit` (1–100, default 100 for omitted or out-of-range values) and optional `before` (server message ID resolved in this room). Pages follow descending immutable sequence. Search uses trimmed `text` (1–2000 code points), matches visible text case-insensitively across retained history, returns `pin: null` and hides spoilers in results. `context` takes `message_id` and returns the original and up to five neighbors on either side.
  - `sync` takes `after`, an exclusive room revision, returning changes in ascending revision order. While `more` is true continue from the returned revision. Always consume the pin, including a null pin. Mutations return the affected row if any. Their revision cannot replace the sync cursor.
  - `react` sets `enabled` for `message_id` and `emoji` (👍 ❤️ 😂 😮 😢 👏). `pin` replaces the single pin or clears it with empty `message_id` (owner only). `edit` with `text` and `delete` require `message_id` and its original author's session. Edits use the send limit. Deletion returns a tombstone with empty text.
- `POST /api/v1/webhook/livekit`: signature verified with `LIVEKIT_API_KEY`/`LIVEKIT_API_SECRET` after the request body is capped at 256 KiB (`webhookMaxBodyBytes`, enforced via `http.MaxBytesReader` before anything reads the body — the LiveKit verifier buffers the whole payload in memory, so the cap bounds the pre-verification cost of anonymous requests); only `ingress_ended` for a `stream:` identity is processed (retire the key via DeleteIngress before releasing the slot). The handler always answers `200` — including for oversized or unsigned bodies, to avoid LiveKit retries. Not called by the SPA.
- `GET /health/ready`: no request body. Under a single ~3 s context derived from the request (`healthReadyTimeout`) it pings SQLite (`dbPinger.PingContext`, satisfied by `*sql.DB`) and calls LiveKit (`lkChecker.ListRooms`, satisfied by `*livekit.RoomServiceClient`) — both checks run concurrently, each seeing the full budget, so a dependency that consumes the whole budget cannot cascade its timeout into a false `"unavailable"` for a healthy one. Both pass -> `200`; any failure -> `503` with the failed check(s) reported as `"unavailable"`. The `503` body is the readiness status JSON, **not** the error envelope — internal error details are never returned (failure reasons are logged server-side with `slog.Warn`). Rate-limited by its own generous bucket (refill 5 req/s, burst 10). Not called by the SPA.
- `GET /metrics`: no request body and no parameters. Serves the default Prometheus registry via `promhttp` (see [network-topology.md](../architecture/network-topology.md) for the metric catalogue): the `corvoicer_*` metrics registered by `server/internal/metrics` — including the request counter and latency histogram fed by `metrics.HTTPMiddleware`, the outermost middleware — plus the standard `go_`/`process_` collectors. The response is the Prometheus text exposition format, not the JSON error envelope. Outside `/api/v1/` and never rate-limited; not called by the SPA.

### Error Code Catalog

| Code | HTTP | Endpoint(s) |
| --- | --- | --- |
| `INVALID_REQUEST` | 400 | all JSON endpoints |
| `INVALID_DISPLAY_NAME` | 400 | create, join |
| `INVALID_ROOM_NAME`, `INVALID_ROOM_MODE` | 400 | create |
| `INVALID_CINEMA_ACTION` | 400 | cinema command validation |
| `CINEMA_ACCESS` | 403 | cinema membership |
| `CINEMA_MODE`, `CINEMA_VERSION`, `CINEMA_PHASE`, `CINEMA_PENDING` | 409 | cinema mode, version, phase or confirmation |
| `CINEMA_FAILED` | 500 | cinema |
| `CHAT_ACCESS` | 403 | chat membership, target, ownership or invalid message references |
| `CHAT_ACTION` | 400 | invalid action, text or reaction |
| `CHAT_FAILED` | 500 | chat persistence |
| `UPDATE_REQUIRED` | 410 | retired GET messages |
| `MESSAGE_ID_CONFLICT` | 409 | messages |
| `INVALID_MESSAGE` | 400 | messages |
| `MISSING_TOKEN` | 400 | join |
| `MISSING_SESSION_ID` | 400 | rejoin, leave, stream start, close |
| `MISSING_FIELDS` | 400 | stream stop, messages |
| `MISSING_ROOM_ID` | 400 | get room, mute, kick, close |
| `MISSING_PARTICIPANT_ID` | 400 | mute, kick |
| `MISSING_REQUESTER_ID` | 400 | mute, kick |
| `PAYLOAD_TOO_LARGE` | 413 | all JSON endpoints (body over 64 KiB) |
| `RATE_LIMITED` | 429 | all `/api/v1/` endpoints except the LiveKit webhook, plus `/health/ready` (any method; rate-limit middleware) |
| `INVALID_ADMIN_TOKEN` | 403 | create |
| `INVALID_TOKEN` | 400 | preview length |
| `INVALID_TOKEN` | 401 | preview, join |
| `ROOM_UNAVAILABLE` | 410 | preview, join, rejoin, stream start, delegation, cinema |
| `ROOM_EXPIRED` | 410 | rejoin, stream start |
| `ROOM_FULL` | 409 | join, rejoin |
| `NOT_OWNER` | 403 | stream start, mute, kick, close, cinema |
| `NOT_BROADCASTER` | 403 | stream stop |
| `PARTICIPANT_KICKED` | 403 | rejoin |
| `STREAM_SLOT_OCCUPIED` | 409 | stream start, delegation offer |
| `BROADCAST_ACTION` | 400 | invalid delegation command |
| `BROADCAST_ACCESS` | 403 | delegation membership, target or role |
| `BROADCAST_CHANGED` | 409 | delegation, stream start |
| `BROADCAST_FAILED` | 500 | delegation |
| `BROADCASTER_GONE` | 409 | stream start |
| `ROOM_NOT_FOUND` | 404 | rejoin, get room, stream start, mute, kick, close |
| `PARTICIPANT_NOT_FOUND` | 404 | rejoin, leave, mute, kick, messages |
| `STREAM_NOT_FOUND` | 404 | stream stop |
| `CREATE_ROOM_FAILED`, `PREVIEW_FAILED`, `JOIN_FAILED`, `REJOIN_FAILED`, `GET_ROOM_FAILED`, `LEAVE_FAILED`, `CLOSE_ROOM_FAILED` | 500 | respective room endpoints |
| `TOKEN_GENERATION_FAILED` | 500 | create, join, rejoin |
| `MUTE_FAILED`, `KICK_FAILED`, `START_STREAM_FAILED`, `STOP_STREAM_FAILED`, `SEND_FAILED` | 500 | respective moderation, stream and message endpoints |
| `INTERNAL_ERROR` | 500 | recovery middleware (panic) |

### Rate Limiting

A per-client token-bucket rate limiter (`middleware.RateLimiter`, constructed in `server/cmd/server/main.go` from the `config` constants) guards the JSON API and the readiness probe:

- Scope: every path under `/api/v1/` except `POST /api/v1/webhook/livekit` (exempt: its body is capped at 256 KiB before signature verification, so an anonymous request carries a bounded cost, and a 429 would only risk dropping LiveKit cleanup events), plus `/health/ready` (limited, every method — the `GET` route also serves `HEAD`: every probe drives a SQLite ping and a LiveKit API call). `/health`, `/metrics` and the SPA (`GET /`) are never limited.
- Buckets: a general bucket (refill 10 req/s, burst 20) applies to every in-scope `/api/v1/` request; `POST /api/v1/rooms/{room_id}/messages` (method `POST` + path prefix `/api/v1/rooms/` + suffix `/messages`) must additionally pass a stricter bucket (refill 1 req/s, burst 5); `POST /api/v1/rooms/{room_id}/chat` (method `POST` + path prefix `/api/v1/rooms/` + suffix `/chat`, which carries both the history sync poll and chat mutations) must additionally pass a chat bucket (refill 2 req/s, burst 10); every request to `/health/ready` (any method — the `GET` route also serves `HEAD`) passes its own generous bucket (refill 5 req/s, burst 10) which no other request class consumes. A request rejected by one bucket consumes nothing from the others; all refill continuously over time.
- Client key: the host part of `RemoteAddr` (the transport-level peer address). Proxy headers are never trusted from arbitrary peers — a client can forge them to rotate keys and bypass per-client limits. Exception: when the peer address falls inside a network listed in `TRUSTED_PROXY_CIDRS` (CSV of CIDRs, default empty, parsed by `config.Load` into `Config.TrustedProxyCIDRs`), the key is the `X-Real-IP` header, which the proxy must overwrite with the real client address on every proxied request (never the append-style `X-Forwarded-For`; the standard nginx config sets `X-Real-IP $remote_addr` at the server level so every proxied location inherits it — `DEPLOY.md` section 12.3); a missing or malformed header falls back to the peer address. This restores per-client buckets behind a reverse proxy while keeping the key unforgeable everywhere else — the remaining trade-off is documented in [network-topology.md](../architecture/network-topology.md).
- An exhausted bucket is answered with `429 RATE_LIMITED`. The limiter is the innermost middleware, so the 429 envelope still carries `X-Request-ID` and is logged by the `Logger` middleware.
- A background sweeper removes buckets idle long enough to have refilled to capacity (recreating them is behavior-neutral); `RateLimiter.Stop()` halts it at shutdown.
- Enforced by `TestRateLimitGeneralBurstThen429`, `TestRateLimitGeneralBucketRecoversOverTime`, `TestRateLimitMessagesBucketRecoversOverTime`, `TestRateLimitMessagesStrictBucket`, `TestRateLimitChatBucket`, `TestRateLimitIndependentBucketsPerIP`, `TestRateLimitExemptPathsAreNotLimited`, `TestRateLimitIgnoresForwardedHeaders`, `TestRateLimitReadinessBucketBurstThen429`, `TestRateLimitReadinessBucketIndependentOfAPIBuckets`, `TestRateLimitTrustedProxyKeysBucketsByRealIP`, `TestRateLimitUntrustedPeerCannotRotateBucketsWithRealIPHeader`, `TestRateLimitTrustedProxyInvalidRealIPFallsBackToPeer`, `TestRateLimitedResponseCarriesRequestID` (middleware suite), `TestConfigConstants`, `TestLoadParsesTrustedProxyCIDRs`, `TestLoadRejectsInvalidTrustedProxyCIDRs` (config suite).

## Initialization

- Routes are registered in `server/cmd/server/main.go` using Go 1.22+ `http.ServeMux` patterns; handlers call `Register(mux)`. `GET /metrics` serves the Prometheus exposition from the default registry (`server/internal/metrics`), registered next to the health probes.
- Middleware wraps the mux: `Metrics -> RequestID -> Recovery -> Logger -> CORS -> RateLimit -> mux`. `metrics.HTTPMiddleware` (`server/internal/metrics`) is outermost so it counts every request (`corvoicer_http_requests_total{method,code}`) and its latency (`corvoicer_http_request_duration_seconds{method}`) with the real response status — including the limiter's `429` rejections and the `500`s `Recovery` writes for panics. The `method` label is normalized to the nine RFC 9110 methods plus `other` (`normalizeMethod`), because `net/http` validates only token grammar — the closed set keeps client-controlled method strings from creating unbounded series — enforced by `TestHTTPMiddlewareNormalizesUnknownMethodToOther` (metrics suite). `RequestID` assigns every request a server-generated id (16 random bytes from `crypto/rand`, hex) that is set on the `X-Request-ID` response header before the inner handlers run; a client-supplied `X-Request-ID` request header is ignored — enforced by `TestRequestIDSetsResponseHeader`, `TestRequestIDIgnoresClientSuppliedHeader` (middleware suite). CORS is configured by `ALLOWED_ORIGINS` (CSV, parsed by `config.Load` into `Config.AllowedOrigins` and validated at startup — every entry must be an absolute `http`/`https` origin with a host and nothing else, so a trailing slash or missing scheme fails fast instead of silently matching no browser `Origin`): an empty list emits no CORS headers (same-origin only — the SPA is served by the same server); a request whose `Origin` header exactly matches an entry gets `Access-Control-Allow-Origin: <origin>` (echo), `Access-Control-Allow-Methods: GET, POST, OPTIONS`, `Access-Control-Allow-Headers: Content-Type, Authorization` and `Vary: Origin`; preflight `OPTIONS` with an allowed origin is answered with `204` without calling the next handler; requests with a missing or non-matching `Origin` continue into the mux without CORS headers — enforced by `TestCORSHeaders`, `TestCORSPreflightShortCircuits`, `TestCORSEmptyAllowedListEmitsNoHeaders`, `TestCORSUnknownOriginGetsNoHeaders` (middleware suite), `TestLoadRejectsInvalidAllowedOrigins` (config suite). The `RateLimit` middleware is a stateful `middleware.RateLimiter` constructed from the rate-limit constants and `Config.TrustedProxyCIDRs` in `config.Load` (see [Rate Limiting](#rate-limiting)) and placed innermost, so CORS preflights short-circuit before it and its `429` responses pass back out through Logger and RequestID; its background sweeper is stopped via `defer rateLimiter.Stop()`.
- `/api/v1/webhook/livekit` receives an `auth.SimpleKeyProvider` built from the LiveKit API key and secret.
- `GET /` serves the embedded `dist` filesystem with SPA fallback to `index.html`.

## Data Flow Across Boundary

- Request: `snake_case` JSON; unknown fields are rejected — enforced by `TestDecodeJSONRejectsUnknownFields` (api suite). Request bodies are capped at 64 KiB (`api.MaxJSONBodyBytes`); larger bodies are rejected with `413 PAYLOAD_TOO_LARGE` before any validation runs — enforced by `TestDecodeJSONRejectsBodyOver64KiB`, `TestDecodeJSONAcceptsBodyJustUnderLimit` (api suite), `TestCreateRoomRejectsOversizedBody` (handlers suite).
- Response: `snake_case` JSON; times are UTC RFC 3339 — enforced by `TestFormatTimeIsUTCRFC3339` (api suite). Every response carries a non-empty `X-Request-ID` header with the server-generated request id (set by the `RequestID` middleware before the inner handlers run, so it is present on error and panic responses too; the request log line's `request_id` equals the header value) — enforced by `TestRequestIDSetsResponseHeader`, `TestLoggerIncludesRequestID` (middleware suite).
- Success statuses are `200` (most) or `201` (room create, message persist).
- `GET /health` writes `{"status":"ok"}` directly.
- `GET /health/ready` runs the two dependency checks concurrently under one bounded (~3 s) context (each check gets the full budget) and writes the readiness status JSON (`200`/`503`) directly via `api.WriteJSON`; it is outside `/api/v1/` but rate-limited by its own generous bucket, and it returns per-check status only — never internal error details.
- `GET /metrics` writes the Prometheus text exposition directly (not JSON); the outermost metrics middleware counts the scrape itself like any other request.

## Error Propagation

- Service sentinel errors (`domain.Err*`) are mapped to the catalog codes by the handlers using `errors.Is`.
- Non-sentinel errors are logged (where applicable) and mapped to a generic `500 <ACTION>_FAILED`; internal details are not returned.
- `api.WriteError(w, status, code, message)` produces the uniform envelope — enforced by `TestWriteErrorEnvelope` (api suite).
- `api.WriteDecodeError(w, err)` maps `api.DecodeJSON` failures: `api.ErrRequestBodyTooLarge` (body over `api.MaxJSONBodyBytes`) -> `413 PAYLOAD_TOO_LARGE`; any other decode error -> `400 INVALID_REQUEST` — enforced by `TestWriteDecodeError` (api suite).
- The recovery middleware converts panics into `500 INTERNAL_ERROR` and logs the stack — enforced by `TestRecoveryReturnsJSONErrorEnvelope` (middleware suite).

## Breaking Change Checklist

- Change a JSON field name/tag -> update `web/src/types/index.ts`, `web/src/services/api.ts`, the consuming components, and this contract. `TestWireTypesMatchTS` (handlers suite) fails until Go and TS agree.
- Add or change an endpoint path/method -> update `web/src/services/api.ts`, `specs/INDEX.md`-linked specs, and the route registration in `server/cmd/server/main.go`.
- Add a new sentinel error -> map it in the handler and add it to the error code catalog above.
- Change validation limits (display name 1–50 UTF-8 runes, text 1–2000, limit 1–100) -> update the frontend validation/UI and this contract.
- Change the error envelope shape -> update `api.WriteError` and every `web/src/services/api.ts` error parser.
- Change the admin-token transport (currently JSON body field `admin_token`) -> update `web/src/services/api.ts`, `README.md` examples, and the create/validate handlers.
- Change the webhook path or event handling -> update the LiveKit configuration and webhook verification.
- Change the rate-limit constants, scope or exemptions -> update `internal/config` (+ `TestConfigConstants`), the [Rate Limiting](#rate-limiting) section above, [security-model.md](../architecture/security-model.md) and [network-topology.md](../architecture/network-topology.md).
- Change the readiness checks (dependencies, timeout, response shape) -> update the `healthReady` wiring in `server/cmd/server/main.go`, the fakes in `server/cmd/server/main_test.go`, this contract and [network-topology.md](../architecture/network-topology.md).
- Change the metrics endpoint, metric names, label kinds or the middleware chain position -> update `server/internal/metrics`, the wiring in `server/cmd/server/main.go`, this contract and [network-topology.md](../architecture/network-topology.md).
