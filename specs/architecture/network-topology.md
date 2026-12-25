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
- The `node_ip` values are placeholders to replace with the host's address (`run.sh` sets `DEV_HOST_IP`, default `127.0.0.1`); `enable_loopback_candidate: true` allows localhost ICE.
- `room.max_participants: 16` mirrors `config.RoomMaxParticipants`; `enable_transcoding: false` mirrors `BypassTranscoding: true` on ingress creation.
- `run.sh` sets `DEV_HOST_IP`, `LIVEKIT_HOST=ws://$DEV_HOST_IP:7880`, `VITE_API_HOST=$DEV_HOST_IP`, `VITE_API_PORT=$SERVER_PORT`, `VITE_LIVEKIT_HOST=ws://$DEV_HOST_IP:7880`, and `USE_HTTPS=true` (default).
- With `USE_HTTPS=true`, `run.sh` passes `TLS_CERT_PATH=.cert/livekit-cert.pem` / `TLS_KEY_PATH=.cert/livekit-key.pem` to the Control API (HTTPS enabled) and sets `VITE_API_SECURE=true` so the Vite proxy targets `https://`.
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
| `ADMIN_TOKEN` | required | Admin token for room creation (>= 8 chars) |
| `ROOM_DEFAULT_TTL` | `24h` | Room TTL (Go duration) |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `ALLOWED_ORIGINS` | empty | CSV list of origins allowed by the CORS middleware (whitespace trimmed, empty entries dropped); empty = no CORS headers (same-origin only) |

Defaults and the required-secret rules are enforced by `TestLoadDefaults`, `TestLoadRejectsShortInviteSecret`, `TestLoadRejectsShortAdminToken` and `TestTLSEnabledRequiresBothPaths` (config suite). Constants in `config.Load` (not env-configurable) — `RoomMaxParticipants = 16`, `ChatRetentionDays = 30`, `ChatMaxPerRoom = 5000`, and the rate-limit constants `RateLimitGeneralPerSecond = 10` / `RateLimitGeneralBurst = 20` (per-IP bucket for `/api/v1/`) and `RateLimitMessagesPerSecond = 1` / `RateLimitMessagesBurst = 5` (strict bucket for `POST .../messages`) — are enforced by `TestConfigConstants` (config suite).

`run.sh` dev defaults: `DEV_HOST_IP`, `LIVEKIT_HOST=ws://$DEV_HOST_IP:7880`, `LIVEKIT_API_KEY=devkey`, `LIVEKIT_API_SECRET=secret-dev-key-min-32-characters!!`, `INVITE_TOKEN_SECRET=invite-secret-dev-key-min-32-chars!!`, `ADMIN_TOKEN=admin-dev-token-12345`, `ROOM_DEFAULT_TTL=24h`, `SERVER_PORT=8080`, `LOG_LEVEL=debug`, `DATABASE_PATH=./server/corvoicer.db`, `USE_HTTPS=true`.

## Logging and Diagnostics

- Server logs are structured JSON written to stdout via `log/slog` (`slog.NewJSONHandler`).
- Every request is assigned a server-generated request id by the `RequestID` middleware: 16 random bytes from `crypto/rand`, hex-encoded to 32 characters. The id is stored in the request context (`middleware.RequestIDFromContext`) and returned to the client in the `X-Request-ID` response header on every response — including error and panic responses, because the header is set before the inner handlers run. A client-supplied `X-Request-ID` request header is never trusted — enforced by `TestRequestIDSetsResponseHeader`, `TestRequestIDIgnoresClientSuppliedHeader`, `TestRequestIDStoredInContext` (middleware suite).
- Request logging (method, path, status, duration_ms, remote, request_id) is emitted by the `Logger` middleware; panics are logged with stack and request_id by `Recovery`. The chain order is `Metrics -> RequestID -> Recovery -> Logger -> CORS -> RateLimit -> mux`: `metrics.HTTPMiddleware` is outermost so every response is counted with its real status code (including the rate limiter's `429` rejections and the `500`s `Recovery` writes for panics), the id is in the context for both the panic log and the request log, and rate-limited `429` rejections are logged like any other request — enforced by `TestLoggerIncludesRequestID`, `TestRecoveryLogIncludesRequestID`, `TestRateLimitedResponseCarriesRequestID` (middleware suite).
- Log levels: `debug`, `info`, `warn`, `error`. Default `info`; `run.sh` sets `debug`.
- LiveKit Server and Ingress log to stdout/stderr per their own `logging.level` config.
- The SPA logs to the browser console via `web/src/utils/logger.ts`; no file logging.

## Application Wiring

- `server/cmd/server/main.go` listens on `BIND_ADDR:PORT` (`127.0.0.1:8080` default); `BIND_ADDR` defaults to loopback, so in production the reverse proxy must reach it (or set `BIND_ADDR`).
- Rate limiting (D-02) is application-level: `middleware.RateLimiter` applies per-IP token buckets to `/api/v1/` (except the LiveKit webhook) using the config constants above, independent of the deployment topology — nginx is an optional component and no `limit_req` configuration is required for protection. The client key is the `RemoteAddr` host only; proxy headers are never trusted, so a reverse-proxied deployment sees all clients as the proxy's address (one shared bucket) — scale the general limits accordingly or complement with proxy-level limiting.
- Health probes: `GET /health` is the liveness probe — a static `{"status":"ok"}` that only proves the process is serving. `GET /health/ready` is the readiness probe: `main.healthReady` pings SQLite (`dbPinger`/`PingContext`, satisfied by `*sql.DB`) and the LiveKit Server API (`lkChecker`/`ListRooms`, satisfied by `*lk.RoomServiceClient`) under a single ~3 s context derived from the request, answering `200 {"status":"ok","checks":{"database":"ok","livekit":"ok"}}` when both pass and `503 {"status":"unavailable","checks":{...}}` otherwise (per-check `ok`/`unavailable`; internal error details are never returned, failures are logged server-side). A `503` means the reverse proxy / orchestrator should stop routing traffic to the instance while the process itself may stay up — that is the liveness/readiness split. Both probes sit outside `/api/v1/` and are never rate-limited.
- Prometheus metrics (D-06): `GET /metrics` serves the default registry's exposition via `promhttp` — the `corvoicer_*` metrics plus the standard `go_`/`process_` collectors. `metrics.HTTPMiddleware` (outermost in the chain, see Logging and Diagnostics) counts `corvoicer_http_requests_total{method,code}` and `corvoicer_http_request_duration_seconds{method}`; webhook events and failures are counted from the composition root (`corvoicer_webhook_events_total{event}`, `corvoicer_webhook_errors_total{kind}` with kinds `verify`/`handle`) as are cleanup pass results (`corvoicer_cleanup_deleted_total{kind}`, `corvoicer_cleanup_errors_total{kind}` with kinds `rooms`/`messages`); the active-entity gauges `corvoicer_active_rooms`, `corvoicer_active_participants` and `corvoicer_active_streams` are refreshed from `metrics.StatsSource` (repository `CountActive` counts, adapted by `main.statsSource`) once at startup and then every 30 s (`gaugeRefreshInterval`) — a failed count leaves that gauge at its previous value. Like the health probes, `/metrics` sits outside `/api/v1/`, is never rate-limited, is not called by the SPA, and takes no input. Prometheus scrapes it directly on the bind address (`127.0.0.1:8080` in the standard deployment); `DEPLOY.md` blocks `/metrics` at the reverse proxy (nginx answers `404`) so the exposition is never publicly reachable, and documents the reference scrape configuration and alert rules (sustained 5xx rate from `corvoicer_http_requests_total`, growing `corvoicer_webhook_errors_total`, sustained `/health/ready` 503s, growing `corvoicer_cleanup_errors_total`).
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
- A room permits at most 16 participants in both `config.RoomMaxParticipants` and `deploy/config/livekit.yaml` `room.max_participants`.

## Anti-Patterns

- **Making LiveKit startup depend on STUN / `use_external_ip: true`** — can crash-loop behind UDP-blocking providers and break WHIP.
- **Leaving `node_ip` empty in production** — ingress 1.4.x then falls back to default STUN and WHIP times out.
- **Advertising IPv6 candidates to OBS clients** — WHIP fails immediately for IPv4-only clients.
- **Pointing the browser at a different LiveKit host on HTTPS pages** — use the `wss://<host>/livekit` proxy path.
- **Exposing `BIND_ADDR` directly to the internet** — keep the proxy in front for TLS.
