# Network Topology

## Context

Corvoicer is deployed as several cooperating services on one host (Control API, LiveKit Server, LiveKit Ingress, Redis) with a reverse proxy in front for TLS in production. The port layout, ICE/NAT settings and host addresses differ between local development and production, and getting them wrong breaks WebRTC (ICE gathering timeouts) or WHIP ingest. Configs live in `deploy/config/`.

## Components

| Component | Role | Config |
| --- | --- | --- |
| Control API (Go) | REST + SPA + LiveKit SDK | requires Reachable LiveKit; `server/internal/config/config.go` |
| LiveKit Server | SFU (rooms, voice, video, chat, signaling) | `deploy/config/livekit.yaml` |
| LiveKit Ingress | WHIP ingest | `deploy/config/ingress.yaml` |
| Redis | LiveKit coordination store | `redis.address: localhost:6379` |
| SQLite | Control API persistence | local file (`DATABASE_PATH`) |
| nginx (prod) | TLS termination + reverse proxy | `DEPLOY.md` |

## Ports

| Service | Port | Protocol |
| --- | --- | --- |
| Redis | 6379 | TCP |
| LiveKit Server HTTP/WS | 7880 | TCP |
| LiveKit Server RTC | 50000–50100 | UDP (and 7881 TCP) |
| LiveKit Ingress WHIP | 7985 | TCP |
| LiveKit Ingress RTC | 60000–60100 | UDP |
| Control API | 8080 (`SERVER_PORT`) | TCP |
| Vite dev server | 5173 | TCP |

## Development Configuration

`deploy/config/livekit.yaml` (`port`, `rtc`, `redis`, `ingress`, `room`) and
`deploy/config/ingress.yaml` (`ws_url`, `rtc_config`, `whip_port`,
`whip_bind_addr`, `enable_transcoding`) are the sources of truth for the dev
values. The invariants that matter:

- LiveKit Server uses the `rtc:` key; Ingress uses `rtc_config:`.
- LiveKit Server has STUN disabled (`stun_servers: []`); Ingress has STUN enabled for LAN discovery.
- Replace the checked-in LAN addresses in both `node_ip` fields, `ws_url` and the advertised Ingress URLs for the target host. `run.sh` leaves YAML unchanged. `enable_loopback_candidate: true` allows localhost ICE.
- `room.max_participants: 16` mirrors `config.RoomMaxParticipants`; `enable_transcoding: false` mirrors `BypassTranscoding: true` on ingress creation.
- `run.sh` defaults to `DEV_HOST_IP=127.0.0.1`, `LIVEKIT_HOST` and `VITE_LIVEKIT_HOST` set to `ws://$DEV_HOST_IP:7880`, and `USE_HTTPS=true`. It passes `VITE_API_HOST=$DEV_HOST_IP` and `VITE_API_PORT=$SERVER_PORT`. A different `DEV_HOST_IP` makes the script bind the API to `0.0.0.0`. Vite listens on all interfaces in either case.
- With `USE_HTTPS=true`, `run.sh` passes `TLS_CERT_PATH` and `TLS_KEY_PATH` to the Control API and sets `VITE_API_SECURE=true` for the proxy. The paths default to `.cert/livekit-cert.pem` and `.cert/livekit-key.pem` under the repository root.
- Vite's own HTTPS reads `web/.cert/cert.pem` and `web/.cert/key.pem` (`web/vite.config.ts`); when those files are absent, the Vite dev server falls back to HTTP with a warning.
- LiveKit Server and Ingress run without TLS in development (`ws://`).

## Production Configuration

- Server has a dedicated public IPv4 address; `node_ip` is pinned to that address on both LiveKit Server and Ingress.
- `use_external_ip: false`; startup must not depend on STUN (providers can block outbound UDP to STUN, which crash-loops LiveKit and breaks WHIP).
- Ingress advertises IPv4 ICE candidates only (`rtc_config.ips.excludes: ["::/0"]`) - an IPv6 candidate fails WHIP clients built on libdatachannel/libjuice (OBS) that lack IPv6. In the checked-in `deploy/config/ingress.yaml` this block is present but commented out; the production config with the exclusion enabled is shown in `DEPLOY.md`.
- Clients behind NAT connect to the server's public host candidate; no TURN server is deployed.
- TLS terminates at nginx (Let's Encrypt); only trusted certificates are used.
- Broken IPv6 routing on the host causes STUN timeouts; fix routing or disable IPv6.
- Deployed as systemd services (`DEPLOY.md`).

## Environment Variables

| Variable | Default | Description |
| --- | --- | --- |
| `SERVER_PORT` | `8080` | HTTP listen port |
| `BIND_ADDR` | `127.0.0.1` | Bind address |
| `TLS_CERT_PATH` / `TLS_KEY_PATH` | empty | When both set, the server serves HTTPS directly (`TLSEnabled`) |
| `DATABASE_PATH` | `./corvoicer.db` | SQLite database file path |
| `LIVEKIT_HOST` | `ws://localhost:7880` | LiveKit WebSocket/API URL returned to clients and used by the SDK |
| `LIVEKIT_API_KEY` | `devkey` | LiveKit API key |
| `LIVEKIT_API_SECRET` | `devsecret` | LiveKit API secret |
| `WHIP_BASE_URL` | empty | Overrides the WHIP URL returned to the streamer |
| `INVITE_TOKEN_SECRET` | required | HMAC signing secret (>= 32 bytes) |
| `ADMIN_TOKEN` or `ADMIN_TOKENS` | exactly one | Single creation key or nonempty JSON array. Each object contains only `id` and `token` strings, once each. Trimmed IDs and raw keys must each be unique and nonblank. Keys require at least 8 bytes. |
| `ROOM_DEFAULT_TTL` | `24h` | Room TTL (Go duration) |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `ALLOWED_ORIGINS` | empty | CSV list of origins allowed by the CORS middleware (whitespace trimmed, empty entries dropped; each entry validated at startup as an absolute `http`/`https` origin — scheme + host, no path/query/userinfo); empty = no CORS headers (same-origin only) |
| `TRUSTED_PROXY_CIDRS` | empty | CSV list of CIDR networks (e.g. `127.0.0.1/32,::1/128`) whose `X-Real-IP` header is trusted as the rate-limit bucket key when the transport-level peer is inside the network; empty = proxy headers never trusted (key is always the `RemoteAddr` host) |

Defaults, the required-secret rules and the `ALLOWED_ORIGINS`/`TRUSTED_PROXY_CIDRS` format validation are enforced by `TestLoadDefaults`, `TestLoadRejectsShortInviteSecret`, `TestLoadRejectsShortAdminToken`, `TestLoadRejectsInvalidAllowedOrigins`, `TestLoadParsesTrustedProxyCIDRs`, `TestLoadRejectsInvalidTrustedProxyCIDRs` and `TestTLSEnabledRequiresBothPaths` (config suite). Constants in `config.Load` (not env-configurable) — `RoomMaxParticipants = 16`, `ChatRetentionDays = 30`, `ChatMaxPerRoom = 5000`, and the rate-limit constants `RateLimitGeneralPerSecond = 10` / `RateLimitGeneralBurst = 20` (per-client bucket for `/api/v1/`), `RateLimitMessagesPerSecond = 1` / `RateLimitMessagesBurst = 5` (strict bucket for `POST .../messages`), `RateLimitChatPerSecond = 2` / `RateLimitChatBurst = 10` (chat bucket for `POST .../chat`) and `RateLimitReadinessPerSecond = 5` / `RateLimitReadinessBurst = 10` (generous bucket for `/health/ready`, every method) — are enforced by `TestConfigConstants` (config suite).

`run.sh` sets local development credentials, `ROOM_DEFAULT_TTL=24h`, `SERVER_PORT=8080`, `LOG_LEVEL=debug` and a database at `$SCRIPT_DIR/server/corvoicer.db` by default. It supplies a default `ADMIN_TOKEN` only if `ADMIN_TOKENS` is unset. The server rejects both variables together even if one is empty.

## Logging and Diagnostics

- Server logs are structured JSON written to stdout via `log/slog` (`slog.NewJSONHandler`).
- Every request is assigned a server-generated request id by the `RequestID` middleware: 16 random bytes from `crypto/rand`, hex-encoded to 32 characters. The id is stored in the request context (`middleware.RequestIDFromContext`) and returned to the client in the `X-Request-ID` response header on every response — including error and panic responses, because the header is set before the inner handlers run. A client-supplied `X-Request-ID` request header is never trusted — enforced by `TestRequestIDSetsResponseHeader`, `TestRequestIDIgnoresClientSuppliedHeader`, `TestRequestIDStoredInContext` (middleware suite).
- Request logging (method, path, status, duration_ms, remote, request_id) is emitted by the `Logger` middleware; panics are logged with stack and request_id by `Recovery`. The chain order is `Metrics -> RequestID -> Recovery -> Logger -> CORS -> RateLimit -> mux`: `metrics.HTTPMiddleware` is outermost so every response is counted with its real status code (including the rate limiter's `429` rejections and the `500`s `Recovery` writes for panics), the id is in the context for both the panic log and the request log, and rate-limited `429` rejections are logged like any other request — enforced by `TestLoggerIncludesRequestID`, `TestRecoveryLogIncludesRequestID`, `TestRateLimitedResponseCarriesRequestID` (middleware suite).
- Log levels: `debug`, `info`, `warn`, `error`. Default `info`; `run.sh` sets `debug`.
- LiveKit Server and Ingress log to stdout/stderr per their own `logging.level` config.
- The SPA logs to the browser console via `web/src/utils/logger.ts`; no file logging.

## Application Wiring

- `server/cmd/server/main.go` listens on `BIND_ADDR:PORT` (`127.0.0.1:8080` default); `BIND_ADDR` defaults to loopback, so in production the reverse proxy must reach it (or set `BIND_ADDR`).
- Rate limiting (D-02) is application-level: `middleware.RateLimiter` applies per-client token buckets to `/api/v1/` (except the LiveKit webhook, whose body is capped at 256 KiB before signature verification) and to `/health/ready` (its own generous bucket, every method — the `GET` route also serves `HEAD`), using the config constants above, independent of the deployment topology — nginx is an optional component and no `limit_req` configuration is required for protection. The client key is the `RemoteAddr` host; proxy headers are never trusted from arbitrary peers (forgeable). Exception: when the peer address is inside a `TRUSTED_PROXY_CIDRS` network, the key is the `X-Real-IP` header, which the proxy must overwrite with the real client address on every proxied request (the append-style `X-Forwarded-For` is never used; the standard nginx config sets `X-Real-IP $remote_addr` at the server level so every proxied location inherits it — nginx inherits `proxy_set_header` only into locations that define none of their own, including the static-assets regex location that also matches `/api/v1/*.js`-style paths — `DEPLOY.md` section 12.3) — this restores per-client buckets behind a reverse proxy. With an empty `TRUSTED_PROXY_CIDRS` behind a proxy, all clients share the proxy's address (one bucket) — that is the documented trade-off; the standard deployment sets `TRUSTED_PROXY_CIDRS=127.0.0.1/32,::1/128` (`DEPLOY.md`).
- Health probes: `GET /health` is the liveness probe — a static `{"status":"ok"}` that only proves the process is serving. `GET /health/ready` is the readiness probe: `main.healthReady` pings SQLite (`dbPinger`/`PingContext`, satisfied by `*sql.DB`) and the LiveKit Server API (`lkChecker`/`ListRooms`, satisfied by `*lk.RoomServiceClient`) — the two checks run concurrently under a single ~3 s context derived from the request, each seeing the full budget, so a dependency that consumes the budget does not misreport a healthy one — answering `200 {"status":"ok","checks":{"database":"ok","livekit":"ok"}}` when both pass and `503 {"status":"unavailable","checks":{...}}` otherwise (per-check `ok`/`unavailable`; internal error details are never returned, failures are logged server-side). A `503` means the reverse proxy / orchestrator should stop routing traffic to the instance while the process itself may stay up — that is the liveness/readiness split. Both probes sit outside `/api/v1/`; `/health/ready` is rate-limited by its own generous bucket (5 req/s, burst 10), `/health` is never rate-limited. `DEPLOY.md` additionally answers `404` for `/health/ready` at the reverse proxy (same-host probing only, like `/metrics`).
- Prometheus metrics (D-06): `GET /metrics` serves the default registry's exposition via `promhttp` — the `corvoicer_*` metrics plus the standard `go_`/`process_` collectors. `metrics.HTTPMiddleware` (outermost in the chain, see Logging and Diagnostics) counts `corvoicer_http_requests_total{method,code}` and `corvoicer_http_request_duration_seconds{method}` — the `method` label is normalized to the nine RFC 9110 methods plus `other` (`metrics.normalizeMethod`, enforced by `TestHTTPMiddlewareNormalizesUnknownMethodToOther`), because `net/http` validates only token grammar and an unnormalized client-controlled label would create unbounded series; webhook events and failures are counted from the composition root (`corvoicer_webhook_events_total{event}`, `corvoicer_webhook_errors_total{kind}` with kinds `verify`/`handle`) as are cleanup pass results (`corvoicer_cleanup_deleted_total{kind}`, `corvoicer_cleanup_errors_total{kind}` with kinds `rooms`/`messages`); the active-entity gauges `corvoicer_active_rooms`, `corvoicer_active_participants` and `corvoicer_active_streams` are refreshed from `metrics.StatsSource` (repository `CountActive` counts, adapted by `main.statsSource`) once at startup and then every 30 s (`gaugeRefreshInterval`) — a failed count leaves that gauge at its previous value. Like the health probes, `/metrics` sits outside `/api/v1/`, is never rate-limited, is not called by the SPA, and takes no input. Prometheus scrapes it directly on the bind address (`127.0.0.1:8080` in the standard deployment); `DEPLOY.md` blocks `/metrics` at the reverse proxy (nginx answers `404`) so the exposition is never publicly reachable, and documents the reference scrape configuration and alert rules (sustained 5xx rate from `corvoicer_http_requests_total`, growing `corvoicer_webhook_errors_total`, sustained `/health/ready` 503s, growing `corvoicer_cleanup_errors_total`).
- `LIVEKIT_HOST` points the Go SDK at LiveKit (`ws://localhost:7880` default).
- `WHIP_BASE_URL` optionally overrides the WHIP URL returned to the streamer (otherwise the URL from LiveKit Ingress is used).
- In the browser, `useLiveKitRoom` derives the LiveKit URL: on an `https:` page it uses `wss://<host>/livekit` (proxied by nginx/Vite); otherwise it uses the server-provided `livekit_url`.
- Vite dev proxy: `/api` -> Control API, `/livekit` -> LiveKit (WebSocket).

## Invariants

- LiveKit Server and Ingress share the same `api_key`/`api_secret` as the Control API's `LIVEKIT_API_KEY`/`LIVEKIT_API_SECRET`.
- Ingress runs with `enable_transcoding: false`, matching `BypassTranscoding: true` on ingress creation.
- The LiveKit room name equals the Corvoicer `room_id`.
- The ingress participant identity is `stream:<room_id>`.
- Production TLS certificates are trusted (no self-signed).
- The API caps active sessions at 16. The development LiveKit room also has a limit of 16. Its participant list includes the Ingress identity, which has no API session.

## Anti-Patterns

- **Making LiveKit startup depend on STUN / `use_external_ip: true`** — can crash-loop behind UDP-blocking providers and break WHIP.
- **Leaving `node_ip` empty in production** — ingress 1.4.x then falls back to default STUN and WHIP times out.
- **Advertising IPv6 candidates to OBS clients** — WHIP fails immediately for IPv4-only clients.
- **Pointing the browser at a different LiveKit host on HTTPS pages** — use the `wss://<host>/livekit` proxy path.
- **Exposing `BIND_ADDR` directly to the internet** — keep the proxy in front for TLS.
