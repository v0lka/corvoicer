# Security Model

## Context

Corvoicer is invite-only and has no user accounts. Every authorization decision is therefore derived from shared secrets (admin token, invite token), server-issued credentials (LiveKit token, WHIP stream key) and opaque participant session IDs. The threat model is defined in `SECURITY.md`; this spec captures the architecture-level rules the code must preserve.

## Trust Boundaries

```
┌──────────────────────────────────────────────────────────────┐
│ Internet / LAN (untrusted) — browsers, OBS, scanners         │
└──────────┬───────────────────────────────────┬───────────────┘
           │ HTTPS (TLS terminated at nginx)    │ WebSocket / WHIP (LiveKit native)
┌──────────▼───────────────────────────────────▼───────────────┐
│ Edge (nginx in production, Vite proxy in dev)                │
└──────────┬───────────────────────────────────┬───────────────┘
           │ same-origin HTTP                  │
┌──────────▼───────────────────────────────────▼───────────────┐
│ Control API (Go): authz, validation, SPA, LiveKit SDK        │
└──────────┬───────────────────────────────────┬───────────────┘
           │ SQLite file                       │ LiveKit API (internal)
┌──────────▼──────────────┐     ┌──────────────▼───────────────┐
│ SQLite (rooms, messages)│     │ LiveKit Server + Redis       │
└─────────────────────────┘     └──────────────────────────────┘
```

## Authentication and Authorization

| Capability | Credential | Check |
| --- | --- | --- |
| Create a room | `admin_token` in request body | `crypto/subtle.ConstantTimeCompare` against `ADMIN_TOKEN` (>= 8 chars) |
| Validate admin token (UI unlock) | `admin_token` in request body | same constant-time compare; returns `{valid}` |
| Join a room | `invite_token` | HMAC-SHA256 + embedded expiry + room open/not expired + capacity |
| Rejoin / leave / chat post | `participant_session_id` (UUID, bearer-equivalent) | existence; chat post also requires an active participant of that room; rejoin also checks room open/not expired and active-participant capacity |
| Start a stream | `participant_session_id` | requester equals `rooms.owner_session_id` |
| Stop a stream | `participant_session_id` + `stream_session_id` | requester equals `stream_sessions.participant_session_id` |
| Mute a participant | `participant_session_id` (requester) | requester equals `rooms.owner_session_id`; target in same room and active |
| Connect to LiveKit | LiveKit JWT | minted by server with `VideoGrant{RoomJoin, Room}`; valid 1 hour |

Every check in that table is enforced server-side: `TestJoinRoomRejects*`, `TestSendMessageRejectsParticipantFromOtherRoom`, `TestSendMessageRejectsInactiveParticipant`, `TestRejoinRoomRejectsClosedAndExpired`, `TestRejoinRoomRejectsFullRoom`, `TestStartStreamRequiresOwner`, `TestStopStreamRequiresBroadcaster`, `TestMuteRequiresOwner`, `TestMuteRejectsTargetInOtherRoom`, `TestMuteRejectsInactiveTarget` (service suite).

Roles are `owner` and `member` (`participant_sessions.role`). The creator is `owner`; everyone joining by invite is `member`. "Broadcaster" is not a stored role — it is derived from the active stream's `participant_session_id`.

## Tokens and Secrets

- **Invite token** — `base64url(roomID:expiresUnix:base64url(hmacSHA256(secret, "roomID:expiresUnix")))`. Only `SHA-256(token)` is stored in `rooms.invite_token_hash`; the raw token exists only in the create response and the client. `INVITE_TOKEN_SECRET` must be >= 32 bytes. When shared as an invite link, the raw token travels in the URL (`?token=` query parameter, with `#token=` fragment as fallback); the SPA reads it and strips the parameter with `history.replaceState` (`web/src/utils/inviteLink.ts`).
- **Admin token** — `ADMIN_TOKEN` env var, >= 8 chars, required at startup; never persisted.
- **LiveKit API key/secret** — env vars, used to sign participant JWTs, ingress API calls and webhook verification.
- **Participant session ID** — UUID v4 used as identity in LiveKit and as the key for rejoin/leave/stream/chat calls; treated as a bearer credential.
- **WHIP credentials** — `whip_url` and bearer `stream_key` returned from `StartStream`; handed to the streamer for OBS configuration.

## Client Publish Constraints

The SPA:

- never requests camera access;
- requests microphone access only when the user first unmutes;
- publishes only the microphone audio track and LiveKit chat messages;
- never publishes video or screen-share tracks via browser APIs.

The only video source in a room is the ingress participant `stream:<room_id>`.

## Transport and Edge

- Production endpoints run over TLS (nginx + Let's Encrypt); only trusted certificates are used; self-signed certificates are not permitted in production.
- The Go server can terminate TLS itself when `TLS_CERT_PATH` and `TLS_KEY_PATH` are both set (`TLSEnabled`) — `TestTLSEnabledRequiresBothPaths` (config suite); otherwise it serves plain HTTP behind the reverse proxy.
- CORS is origin-allowlisted via `ALLOWED_ORIGINS` (CSV, trimmed, empty entries dropped; empty by default). Entries are validated at startup: each must be an absolute `http`/`https` origin — scheme and host only, no path, query, fragment or userinfo — because the middleware matches origins exactly and a malformed entry would silently match no browser `Origin` (fail fast instead). With an empty list no CORS headers are emitted (same-origin only — the SPA is served by the Control API itself). With a list, a request whose `Origin` matches an entry exactly gets `Access-Control-Allow-Origin: <origin>` (echo, never `*`), `GET, POST, OPTIONS` methods, `Content-Type, Authorization` headers and `Vary: Origin`; preflight `OPTIONS` with an allowed origin short-circuits with `204`; non-matching origins get no CORS headers — `TestCORSHeaders`, `TestCORSPreflightShortCircuits`, `TestCORSEmptyAllowedListEmitsNoHeaders`, `TestCORSUnknownOriginGetsNoHeaders` (middleware suite), `TestLoadParsesAllowedOrigins`, `TestLoadRejectsInvalidAllowedOrigins` (config suite).
- `api.DecodeJSON` rejects unknown JSON fields (`DisallowUnknownFields`) and caps request bodies at 64 KiB (`api.MaxJSONBodyBytes`, enforced via `http.MaxBytesReader`); larger bodies are answered `413 PAYLOAD_TOO_LARGE` — `TestDecodeJSONRejectsUnknownFields`, `TestDecodeJSONRejectsBodyOver64KiB`, `TestDecodeJSONAcceptsBodyJustUnderLimit`, `TestWriteDecodeError` (api suite). The LiveKit webhook body is capped at 256 KiB before signature verification (`webhookMaxBodyBytes`): the LiveKit verifier buffers the whole payload in memory before checking the signature, so the cap bounds the pre-verification cost of anonymous requests; oversized bodies follow the same path as signature failures (counted in `corvoicer_webhook_errors_total`, answered `200`).

## Rate Limiting

Application-level per-client token buckets protect the Control API without depending on any reverse proxy (D-02: nginx is optional, and protection must not rely on `limit_req` configuration):

- Every `/api/v1/` request except the LiveKit webhook passes a general per-client bucket (refill 10 req/s, burst 20); `POST /api/v1/rooms/{room_id}/messages` must additionally pass a stricter bucket (refill 1 req/s, burst 5); every request to `/health/ready` (any method — the `GET` route also serves `HEAD`) passes its own generous bucket (refill 5 req/s, burst 10) — every probe drives a SQLite ping and a LiveKit API call, so the endpoint must not be an anonymous lever on the dependencies. Exhausted buckets answer `429 RATE_LIMITED` — see [http-api.md](../contracts/http-api.md).
- The default client key is the host part of `RemoteAddr` — the transport-level peer address; proxy headers are ignored from arbitrary peers (forgeable). Exception: when the peer is inside a `TRUSTED_PROXY_CIDRS` network (default empty), the key is the `X-Real-IP` header — the proxy must overwrite it with the real client address on every proxied request, and the standard nginx config guarantees that by defining `proxy_set_header X-Real-IP $remote_addr` at the server level (nginx inherits these directives into a location only when it defines none of its own, so every proxied location — including the static-assets regex location that also matches `/api/v1/*.js`-style paths — carries the overwritten header; `DEPLOY.md` section 12.3), so clients cannot pre-forge it; `X-Forwarded-For` is never used. This restores per-client buckets behind a reverse proxy; with an empty list behind a proxy, all proxied clients share the proxy's address (one bucket) — the trade-off documented in [network-topology.md](../architecture/network-topology.md).
- `POST /api/v1/webhook/livekit` is exempt: its body is capped at 256 KiB before signature verification, so an anonymous request carries a bounded cost, and the verified events come from the LiveKit Server — a 429 would only risk dropping `ingress_ended` cleanup.
- `/health`, `/metrics` and the SPA are outside `/api/v1/` and never limited.
- The limits are constants in `config.Load`; `TRUSTED_PROXY_CIDRS` entries are validated at startup — `TestConfigConstants`, `TestLoadParsesTrustedProxyCIDRs`, `TestLoadRejectsInvalidTrustedProxyCIDRs` (config suite); the limiter behavior is pinned by the `TestRateLimit*` tests (middleware suite).

## Accepted Risks (from SECURITY.md)

| Risk | Status |
| --- | --- |
| Participant session IDs are bearer-equivalent UUIDs | Accepted; leaking a UUID allows impersonation |
| Room info and chat history readable by anyone with a room ID | Accepted |
| `localStorage` persists participant session data (key `corvoicer_session`) | Accepted; XSS in the SPA context can read it |
| Invite token carried in a shared link (`?token=` / `#token=`) | Accepted; the link recipient already needs the token to join. `parseInviteTokenFromLocation` strips the parameter with `history.replaceState` after reading it, but the raw token can still be observed in browser history, proxy/access logs on the initial request and outgoing referrer headers. Tokens are room-scoped and expire with the room TTL; the raw-token copy flow remains available |
| Default dev secrets in `run.sh` | Dev only; must not be used in production |
| Logs include client IP (`remote`) | Accepted for operations |
| Single SQLite connection | Accepted; bounds write throughput |

## Invariants

- Every privileged action verifies ownership or broadcaster identity server-side; the UI never grants access on its own (service suite, table above).
- Admin token comparison is constant-time; invite token signature comparison uses `hmac.Equal` — `TestInviteTokenRejectsTamperedSignature` (service suite).
- Raw invite tokens are never persisted; only their SHA-256 hash is stored — `TestHashTokenIsSHA256OfToken` (service suite).
- An invite token received via URL (`?token=` first, then `#token=`) is stripped from the address bar with `history.replaceState` after reading it (`parseInviteTokenFromLocation`); invite links encode the raw token with `URLSearchParams` (`buildInviteLink`) — pinned by `web/src/utils/inviteLink.test.ts` (web suite).
- `INVITE_TOKEN_SECRET` (< 32 bytes) or a missing `ADMIN_TOKEN` prevents server start — `TestLoadRejectsShortInviteSecret`, `TestLoadRejectsMissingInviteSecret`, `TestLoadRejectsMissingAdminToken` (config suite).
- LiveKit access tokens expire after one hour.
- Clients never publish video or request the camera.
- Every `/api/v1/` request except the LiveKit webhook, plus every request to `/health/ready` (any method), passes a per-client token bucket keyed by the `RemoteAddr` host — or by `X-Real-IP` when the peer is a `TRUSTED_PROXY_CIDRS` network (proxy headers from anyone else are never trusted); exhausted buckets answer `429 RATE_LIMITED` — `TestRateLimitGeneralBurstThen429`, `TestRateLimitExemptPathsAreNotLimited`, `TestRateLimitIgnoresForwardedHeaders`, `TestRateLimitReadinessBucketAppliesToEveryMethod`, `TestRateLimitTrustedProxyKeysBucketsByRealIP`, `TestRateLimitUntrustedPeerCannotRotateBucketsWithRealIPHeader` (middleware suite), `TestConfigConstants` (config suite).
- The server never returns internal error details in HTTP responses; errors map to stable `code` values and are logged via `slog` — `TestWriteErrorEnvelope` (api suite), `TestRecoveryReturnsJSONErrorEnvelope` (middleware suite).
- Migrations run inside a transaction before the server starts serving — `TestMigrationsRecorded` (sqlite suite).

## Anti-Patterns

- **Trusting a client-supplied role or owner flag** — roles come from the database, never from request bodies.
- **Persisting raw invite tokens or admin tokens** — store only hashes/side secrets as described above.
- **Logging tokens or secrets** — never log invite tokens, admin tokens, API secrets or WHIP stream keys.
- **Returning SQL/SDK error text** to clients — map to `{error:{code,message}}`.
- **Adding camera/screen-share capture** — violates the product's publish constraints and the exclusion list in [product-scope.md](product-scope.md).
- **Using `==` for secret comparison** — use constant-time comparison.
