# Corvoicer

Voice and video chat platform built around [LiveKit](https://livekit.io/). A Go control-api server manages rooms, participants, streams, and chat messages, serving a web-based SPA for the user interface.

## Architecture

```
deploy/                  Configuration files for LiveKit and Ingress
  config/                  livekit.yaml, ingress.yaml
server/                  Go control-api server (REST, SQLite, LiveKit SDK, embedded SPA)
  cmd/server/              main.go (composition root), embedded migrations, embedded SPA (dist/)
    migrations/            SQL schema migrations (001..003)
  internal/
    api/                   transport helpers: DecodeJSON, WriteJSON, WriteError, FormatTime
      handlers/            HTTP handlers (rooms, stream, messages)
      middleware/          Recovery, Logger, CORS
    config/                env parsing + validation
    domain/                entities and sentinel errors
    livekit/               LiveKit adapters (tokens, ingress, room service)
    repository/            repository interfaces
      sqlite/              SQLite implementations, migration runner, cleanup runner
    service/               business logic (room, stream, message, invite)
    architecture/          guard tests for layering rules
    specdoc/               guard tests for the specs/ tree
specs/                   Specification tree (architecture, domains, contracts, ADRs)
web/                     React + TypeScript + Tailwind CSS (Vite)
  src/                     components, hooks, stores, services, types, utils
SECURITY.md              Security policy (threat model, rules for contributors/agents)
DEPLOY.md                Production deployment guide
run.sh                   Local development orchestrator
```

The **server** exposes a JSON REST API and serves the built SPA at the root path. The **web** frontend talks to the server over same-origin HTTP and connects directly to LiveKit for real-time audio/video.

Detailed specifications live in `specs/` — start at [`specs/INDEX.md`](specs/INDEX.md).

## Prerequisites

| Tool                                                  | Version                  | Purpose                          |
| ----------------------------------------------------- | ------------------------ | -------------------------------- |
| [Redis](https://redis.io/)                            | 7+                       | LiveKit coordination store       |
| [LiveKit Server](https://docs.livekit.io/)            | 1.9 (verified with 1.9.2) | Real-time SFU                   |
| [LiveKit Ingress](https://github.com/livekit/ingress) | 1.4+                     | Stream ingest (WHIP)             |
| [Go](https://go.dev/dl/)                              | 1.26+ (`go.mod`: 1.26.8) | Server                           |
| [Node.js](https://nodejs.org/)                        | 22.22.2+ (22.x), 24.15+ (24.x) or 26+ (lint/test tooling: `^22.22.2 \|\| ^24.15.0 \|\| >=26`; Vite 6: `^18 \|\| ^20 \|\| >=22`) | Frontend build (npm) |
| netcat (nc)                                           | any                      | Used by `run.sh` for port checks |

**For production deployment**, see [DEPLOY.md](DEPLOY.md) for detailed server setup instructions.

## Quick Start

### Installation (macOS)

```bash
brew install redis livekit go node
```

For Ingress, build from source (see [DEPLOY.md](DEPLOY.md) section 5).

### Installation (Linux)

```bash
# Ubuntu/Debian
sudo apt install redis-server golang nodejs

# LiveKit Server
curl -sSL https://get.livekit.io | bash
```

For Ingress, build from source (see [DEPLOY.md](DEPLOY.md) section 5).

### Local Development

Start all services:

```bash
./run.sh
```

This will:

1. Start Redis locally (port 6379)
2. Start LiveKit Server (7880) and Ingress (7985)
3. Build and run the Go server
4. Start the Vite frontend dev server with hot reload (5173)

Access at **http://127.0.0.1:5173** (or `https://` when Vite finds `web/.cert/cert.pem` + `web/.cert/key.pem`).

Press `Ctrl+C` to stop all services.

> **HTTPS default.** `run.sh` defaults to `USE_HTTPS=true`: the control-api serves HTTPS using `.cert/livekit-cert.pem` and `.cert/livekit-key.pem`. That directory is git-ignored, so on a fresh clone either create a self-signed pair or disable HTTPS:
>
> ```bash
> # Option A: self-signed cert for local dev
> mkdir -p .cert && openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
>   -keyout .cert/livekit-key.pem -out .cert/livekit-cert.pem -subj "/CN=localhost"
>
> # Option B: plain HTTP everywhere
> USE_HTTPS=false ./run.sh
> ```

#### Selective startup

```bash
./run.sh --infra      # Infrastructure only (Redis, LiveKit, Ingress)
./run.sh --server     # Server only (requires infrastructure running)
./run.sh --frontend   # Frontend dev server only
./run.sh --help       # Show help
```

#### Environment Variables

The script uses sensible defaults, but you can override them:

```bash
SERVER_PORT=9000 LOG_LEVEL=info ./run.sh
```

| Variable              | Default                                | Description                                       |
| --------------------- | -------------------------------------- | ------------------------------------------------- |
| `DEV_HOST_IP`         | `127.0.0.1`                            | Host IP used in LiveKit/Vite URLs (LAN access)    |
| `USE_HTTPS`           | `true`                                 | Enable HTTPS for control-api (and Vite API proxy) |
| `TLS_CERT_PATH`       | `./.cert/livekit-cert.pem`             | TLS certificate for the control-api               |
| `TLS_KEY_PATH`        | `./.cert/livekit-key.pem`              | TLS key for the control-api                       |
| `SERVER_PORT`         | `8080`                                 | Control API port                                  |
| `DATABASE_PATH`       | `./server/corvoicer.db`                | SQLite database path                              |
| `LIVEKIT_HOST`        | `ws://$DEV_HOST_IP:7880`               | LiveKit WebSocket URL                             |
| `LIVEKIT_API_KEY`     | `devkey`                               | LiveKit API key                                   |
| `LIVEKIT_API_SECRET`  | `secret-dev-key-min-32-characters!!`   | LiveKit API secret                                |
| `INVITE_TOKEN_SECRET` | `invite-secret-dev-key-min-32-chars!!` | HMAC secret for invites (min 32)                  |
| `ADMIN_TOKEN`         | `admin-dev-token-12345`                | Admin token for room creation (min 8)             |
| `ROOM_DEFAULT_TTL`    | `24h`                                  | Room lifetime (Go duration)                       |
| `LOG_LEVEL`           | `debug`                                | Log level: debug, info, warn, error               |

`run.sh` also exports `VITE_API_HOST`, `VITE_API_PORT`, `VITE_API_SECURE` and `VITE_LIVEKIT_HOST` for the Vite dev proxy (`web/vite.config.ts`).

### Manual Server Setup

If you prefer running the server manually without `run.sh`:

```bash
cd server

# The SPA is embedded at build time; server/cmd/server/dist must not be empty
mkdir -p cmd/server/dist && echo '<!doctype html>' > cmd/server/dist/index.html

export LIVEKIT_HOST="ws://127.0.0.1:7880"
export LIVEKIT_API_KEY="devkey"
export LIVEKIT_API_SECRET="secret-dev-key-min-32-characters!!"
export INVITE_TOKEN_SECRET="invite-secret-dev-key-min-32-chars!!"
export ADMIN_TOKEN="admin-dev-token-12345"
export LOG_LEVEL="debug"

go build -o server ./cmd/server/
./server
```

### Web Frontend

For development with hot reload, run the Vite dev server:

```bash
cd web
npm install
npm run dev
```

The dev server listens on port `5173` (`host: true`) and proxies `/api` to the control API (`VITE_API_HOST:VITE_API_PORT`, `https` when `VITE_API_SECURE=true`) and `/livekit` to LiveKit (`VITE_LIVEKIT_HOST`). Vite enables HTTPS only when `web/.cert/cert.pem` and `web/.cert/key.pem` exist.

For a production build (embedded into the server binary):

```bash
cd web
npm run build
# Copy dist/ into server embed location
mkdir -p ../server/cmd/server/dist
rm -rf ../server/cmd/server/dist/*
cp -r dist/* ../server/cmd/server/dist/
```

## Server Configuration

All configuration is via environment variables (`server/internal/config/config.go`):

| Variable              | Default                              | Description                                              |
| --------------------- | ------------------------------------ | -------------------------------------------------------- |
| `SERVER_PORT`         | `8080`                               | HTTP listen port                                         |
| `BIND_ADDR`           | `127.0.0.1`                          | Bind address                                             |
| `TLS_CERT_PATH`       | _(empty)_                            | Path to TLS certificate (HTTPS when both TLS paths set)  |
| `TLS_KEY_PATH`        | _(empty)_                            | Path to TLS key                                          |
| `DATABASE_PATH`       | `./corvoicer.db`                     | SQLite database file path                                |
| `LIVEKIT_HOST`        | `ws://localhost:7880`                | LiveKit WebSocket URL (also returned to clients)         |
| `LIVEKIT_API_KEY`     | `devkey`                             | LiveKit API key                                          |
| `LIVEKIT_API_SECRET`  | `devsecret`                          | LiveKit API secret (tokens, ingress, webhook signature)  |
| `WHIP_BASE_URL`       | _(empty)_                            | Overrides the WHIP URL returned to the streamer          |
| `INVITE_TOKEN_SECRET` | _(required)_                         | Secret for signing invite tokens (min 32 bytes)          |
| `ADMIN_TOKEN`         | _(required)_                         | Admin token for room creation (min 8 chars)              |
| `ROOM_DEFAULT_TTL`    | `24h`                                | Room time-to-live (Go duration format)                   |
| `LOG_LEVEL`           | `info`                               | Log level: `debug`, `info`, `warn`, `error`              |
| `ALLOWED_ORIGINS`     | _(empty)_                            | Origins allowed by CORS (comma-separated; validated at startup — absolute `http`/`https` origins only); empty = no CORS headers (same-origin only) |
| `TRUSTED_PROXY_CIDRS` | _(empty)_                            | CIDR networks whose `X-Real-IP` is trusted for rate-limit bucket keys (e.g. `127.0.0.1/32,::1/128` behind nginx); empty = proxy headers never trusted |

Loading fails fast when `INVITE_TOKEN_SECRET` is missing/shorter than 32 bytes, `ADMIN_TOKEN` is missing/shorter than 8 chars, `ROOM_DEFAULT_TTL` is not a valid duration, an `ALLOWED_ORIGINS` entry is not an absolute `http`/`https` origin (scheme + host, no path/query/userinfo), or a `TRUSTED_PROXY_CIDRS` entry is not valid CIDR notation.

Not configurable via environment (constants in `config.Load`): max participants per room `16`, chat retention `30` days, max messages per room `5000`.

## Network Architecture

### Development (Localhost / LAN)

All services run on `127.0.0.1` by default. In [`deploy/config/livekit.yaml`](deploy/config/livekit.yaml) STUN is disabled (`stun_servers: []`) to avoid ICE gathering timeouts on systems with broken IPv6 routing; [`deploy/config/ingress.yaml`](deploy/config/ingress.yaml) keeps STUN enabled for LAN discovery. Both configs carry a `node_ip` placeholder (`192.168.1.53`) to replace with your host address (`DEV_HOST_IP`).

LiveKit Server and Ingress run without TLS in development (`ws://`, `http://`); TLS termination is done by the control-api (`USE_HTTPS=true`) and, in production, by a reverse proxy.

### Production

For production deployment with a dedicated public IPv4 address, see [DEPLOY.md](DEPLOY.md) which covers:

- Server requirements and preparation
- Redis, LiveKit Server, and Ingress installation
- SSL certificates with Let's Encrypt
- Nginx reverse proxy configuration
- systemd service setup
- Firewall configuration

Production RTC configuration notes (details in DEPLOY.md sections 8-9 and troubleshooting 20.7-20.10):

- LiveKit Server and Ingress are pinned to the server's public IPv4 via `node_ip`. Do not use `use_external_ip: true` and do not make startup depend on STUN: providers may block outgoing UDP to STUN ports, which crash-loops LiveKit and breaks WHIP.
- Ingress advertises IPv4 candidates only (`rtc_config.ips.excludes: ["::/0"]`): an IPv6 candidate in the SDP answer instantly fails WHIP clients built on libdatachannel/libjuice (OBS) without IPv6 connectivity.
- Clients behind NAT need no server-side STUN: they connect to the server's public-IP host candidate.
- LiveKit Server must be configured with `webhook:` pointing at `https://YOUR_DOMAIN/api/v1/webhook/livekit` so that a dead stream (`ingress_ended`) frees the stream slot (DEPLOY.md section 8.2).

## API Reference

Base URL: `http://localhost:8080` (or `https://localhost:8080` when TLS is enabled)

Requests and responses are `snake_case` JSON. Unknown request fields are rejected (`400 INVALID_REQUEST`), request bodies are capped at 64 KiB (`413 PAYLOAD_TOO_LARGE`), and requests are rate-limited per client IP — 10 req/s with burst 20 generally, 1 req/s with burst 5 for message posts, 5 req/s with burst 10 for the `/health/ready` probe (any method; `429 RATE_LIMITED`; the LiveKit webhook — whose body is capped at 256 KiB before signature verification — `/health` and `/metrics` are exempt). The bucket key is the transport-level peer address; when the peer is inside `TRUSTED_PROXY_CIDRS`, the key is the `X-Real-IP` the proxy overwrites, so per-client buckets survive a reverse proxy. Every response carries an `X-Request-ID` header matching the `request_id` in the server logs. Errors use the envelope `{"error":{"code":"...","message":"..."}}`.

### Health & SPA

| Method | Path            | Description                                                                                                   |
| ------ | --------------- | ------------------------------------------------------------------------------------------------------------- |
| GET    | `/health`       | Liveness: returns `{"status":"ok"}`                                                                           |
| GET    | `/health/ready` | Readiness: SQLite ping + LiveKit API check -> `200 {"status":"ok","checks":{"database":"ok","livekit":"ok"}}` or `503 {"status":"unavailable",...}` (per-check status) |
| GET    | `/metrics`      | Prometheus exposition (`corvoicer_*` request/webhook/cleanup/active-entity metrics plus `go_*`/`process_*`); ops endpoint, not called by the SPA |
| GET    | `/`             | Embedded SPA assets (fallback `index.html`)                                                                   |

### Auth

| Method | Path                                 | Description                                          |
| ------ | ------------------------------------ | ---------------------------------------------------- |
| POST   | `/api/v1/auth/validate-admin-token`  | Check admin token. Body: `{"admin_token":"..."}` -> `{"valid": bool}` |

### Rooms

| Method | Path                                                              | Description                                                                    |
| ------ | ----------------------------------------------------------------- | ------------------------------------------------------------------------------ |
| POST   | `/api/v1/rooms`                                                   | Create a room (owner). Body: `{"owner_display_name":"...","admin_token":"..."}` -> `201` |
| POST   | `/api/v1/rooms/join`                                              | Join via invite. Body: `{"invite_token":"...","display_name":"..."}`           |
| POST   | `/api/v1/rooms/rejoin`                                            | Restore an existing participant session. Body: `{"participant_session_id":"..."}` |
| GET    | `/api/v1/rooms/{room_id}`                                         | Room info (`status`, `active_stream`, `active_broadcaster_session_id`, `participant_count`) |
| POST   | `/api/v1/rooms/{room_id}/leave`                                   | Leave room. Body: `{"participant_session_id":"..."}` -> `{"left": true}`       |
| POST   | `/api/v1/rooms/{room_id}/close`                                   | Owner closes the room for everyone (idempotent). Body: `{"participant_session_id":"..."}` -> `{"closed": true}`. Ends the active stream, disconnects every active participant (LiveKit `RemoveParticipant` + `left_at`). After close, join/rejoin answer `410 ROOM_UNAVAILABLE`. |
| POST   | `/api/v1/rooms/{room_id}/participants/{participant_session_id}/mute` | Owner mute/unmute. Body: `{"participant_session_id":"<owner>","muted":true}` -> `{"ok": true}` |
| POST   | `/api/v1/rooms/{room_id}/participants/{participant_session_id}/kick` | Owner kicks a participant (idempotent). Body: `{"participant_session_id":"<owner>"}` -> `{"kicked": true}`. Disconnects the target in LiveKit (`RemoveParticipant`) and marks the session `kicked` + `left_at`. A kicked session cannot rejoin (`403 PARTICIPANT_KICKED`); re-entry requires a fresh join with the invite token (new session). |

- Create returns `room_id`, `invite_token`, `invite_url`, `owner_session_id`, `livekit_token`, `livekit_url`.
- Join returns `room_id`, `participant_session_id`, `livekit_token`, `livekit_url`, `role`, `muted_by_owner`, and `active_stream` (when a stream is live).
- Display names are 1-50 characters. A broadcaster's `leave` also deletes the ingress, ends the stream and frees the slot.

### Streams (OBS over WHIP)

| Method | Path                                   | Description                                                                          |
| ------ | -------------------------------------- | ------------------------------------------------------------------------------------ |
| POST   | `/api/v1/rooms/{room_id}/stream/start` | Start streaming (owner only). Body: `{"participant_session_id":"..."}` -> `stream_session_id`, `whip_url`, `whip_bearer_token`, `ingress_id`, `ingress_participant_identity` |
| POST   | `/api/v1/rooms/{room_id}/stream/stop`  | Stop streaming (broadcaster). Body: `{"participant_session_id":"...","stream_session_id":"..."}` -> `{"stopped": true}` |

The slot is freed by `stream/stop`, by the broadcaster leaving, or by the LiveKit `ingress_ended` webhook.

### Messages

| Method | Path                                                 | Description                                                                            |
| ------ | ---------------------------------------------------- | -------------------------------------------------------------------------------------- |
| POST   | `/api/v1/rooms/{room_id}/messages`                   | Send message. Body: `{"participant_session_id","client_message_id","text"}` -> `201` `message_id`, `persisted_at` |
| GET    | `/api/v1/rooms/{room_id}/messages?limit=N&before=ID` | Chat history, newest first (default/max `limit` 100, `before` = message ID cursor)      |

Text is 1-2000 characters (counted as UTF-8 runes). `client_message_id` deduplicates retries.

### Webhook

| Method | Path                          | Description                                                                      |
| ------ | ----------------------------- | -------------------------------------------------------------------------------- |
| POST   | `/api/v1/webhook/livekit`     | LiveKit webhook (signature verified with `LIVEKIT_API_KEY`/`LIVEKIT_API_SECRET`). Handles `ingress_ended` for `stream:<room_id>` identities; always answers `200` |

### Error Codes

`INVALID_REQUEST`, `INVALID_DISPLAY_NAME`, `MISSING_TOKEN`, `MISSING_SESSION_ID`, `MISSING_FIELDS`, `MISSING_ROOM_ID`, `MISSING_PARTICIPANT_ID`, `MISSING_REQUESTER_ID` (400), `INVALID_TOKEN` (401), `INVALID_ADMIN_TOKEN` / `NOT_OWNER` / `NOT_BROADCASTER` / `PARTICIPANT_KICKED` (403), `ROOM_NOT_FOUND` / `PARTICIPANT_NOT_FOUND` / `STREAM_NOT_FOUND` (404), `ROOM_FULL` / `STREAM_SLOT_OCCUPIED` (409), `ROOM_UNAVAILABLE` / `ROOM_EXPIRED` (410), `PAYLOAD_TOO_LARGE` (413, JSON body over 64 KiB), `RATE_LIMITED` (429, per-client rate limit on `/api/v1/` and `/health/ready`), `*_FAILED` actions and `INTERNAL_ERROR` (500). The full catalog is in [`specs/contracts/http-api.md`](specs/contracts/http-api.md).

## Development

### Server

Run with debug logging:

```bash
cd server
export LOG_LEVEL="debug"
export INVITE_TOKEN_SECRET="invite-secret-dev-key-min-32-chars!!"
export ADMIN_TOKEN="admin-dev-token-12345"
export LIVEKIT_API_SECRET="secret-dev-key-min-32-characters!!"
go build -o server ./cmd/server/ && ./server 2>&1 | jq .
```

Test and lint:

```bash
cd server
go vet ./...
go test ./...
```

`go test ./...` includes guard suites that fail on structural drift: layering rules (`internal/architecture`), spec structure (`internal/specdoc`), Go↔TS wire-type sync (`internal/api/handlers`), config defaults/constants (`internal/config`), schema contract (`internal/repository/sqlite`), plus service rules (rooms, invites, streams, chat, mute, kick).

### Frontend

Start the Vite dev server:

```bash
cd web
npm run dev
```

Typecheck / lint / test / build:

```bash
cd web
npx tsc --noEmit
npm run lint    # eslint src
npm test        # vitest run
npm run build   # tsc && vite build
```

### Testing the API

```bash
# Health check
curl http://localhost:8080/health

# Create a room (admin token goes in the JSON body)
curl -X POST http://localhost:8080/api/v1/rooms \
  -H 'Content-Type: application/json' \
  -d '{"owner_display_name": "Alice", "admin_token": "admin-dev-token-12345"}'

# Join a room (use invite_token from the create response)
curl -X POST http://localhost:8080/api/v1/rooms/join \
  -H 'Content-Type: application/json' \
  -d '{"invite_token": "<token>", "display_name": "Bob"}'

# Send a chat message
curl -X POST http://localhost:8080/api/v1/rooms/<room_id>/messages \
  -H 'Content-Type: application/json' \
  -d '{"participant_session_id": "<session>", "client_message_id": "m-1", "text": "hello"}'
```

## Database

The server uses SQLite (`modernc.org/sqlite`, WAL mode). The schema is applied automatically on startup via migrations embedded from `server/cmd/server/migrations/` (current versions: `001_initial_schema`, `002_drop_source_columns`, `003_add_muted_by_owner`, `004_add_kicked`); applied versions are recorded in `schema_migrations`.

Tables: `rooms`, `participant_sessions`, `stream_sessions`, `chat_messages` (plus `schema_migrations`).

A background cleanup job runs every 5 minutes to expire old rooms and purge chat messages older than the retention period (30 days by default). Per-room chat history is capped at 5000 messages (oldest are dropped on insert).

## Specifications

Specifications live in [`specs/`](specs/INDEX.md): architecture (layers, data flow, security model, network topology, product scope), domains (rooms, participants, streaming, voice, chat), contracts (HTTP API, LiveKit, persistence, web server) and ADRs (`specs/decisions/`). Format and update rules are in [`specs/META.md`](specs/META.md).

When you change an endpoint, a JSON field, an env var default or a port, update the matching spec — `go test ./...` enforces INDEX sync, cross-references, Key Files paths and template sections.

## Security

See [SECURITY.md](SECURITY.md) for the threat model, endpoint attack surface, secure coding rules and accepted trade-offs. Do not commit secrets; production secrets are generated in [DEPLOY.md](DEPLOY.md) section 7.

## Commands Reference

### Development

```bash
./run.sh                   # Start all services
./run.sh --infra           # Infrastructure only (Redis + LiveKit + Ingress)
./run.sh --server          # Server only
./run.sh --frontend        # Frontend dev server only
```

### Server

```bash
cd server
go build -o server ./cmd/server/   # Build (needs non-empty server/cmd/server/dist)
./server                           # Run (requires env vars)
go vet ./...                       # Lint
go test ./...                      # Tests + guard suites
```

### Frontend

```bash
cd web
npm install                # Install dependencies
npm run dev                # Dev server with hot reload
npm run build              # Production build (tsc + vite build)
npx tsc --noEmit           # Typecheck only
npm run lint               # ESLint
npm test                   # Vitest
```
