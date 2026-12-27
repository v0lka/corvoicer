# Corvoicer

Corvoicer is a self-hosted web app for voice chat, text chat and one shared OBS broadcast per room. **Stream** lets people play together on voice while others watch. **Cinema** adds readiness checks, countdowns, breaks and film polls. A Go server serves the SPA and manages rooms, chat history and broadcast permissions. [LiveKit](https://livekit.io/) carries voice, video and live messages.

## Architecture

```
deploy/                  Configuration files for LiveKit and Ingress
  config/                  livekit.yaml, ingress.yaml
server/                  Go control-api server (REST, SQLite, LiveKit SDK, embedded SPA)
  cmd/server/              main.go (composition root), embedded migrations, embedded SPA (dist/)
    migrations/            SQL schema migrations (001..009)
  internal/
    api/                   transport helpers: DecodeJSON, WriteJSON, WriteError, FormatTime
      handlers/            HTTP handlers (rooms, Cinema, broadcasts, chat)
      middleware/          Request ID, recovery, logging, CORS, rate limits
    config/                env parsing + validation
    domain/                entities and sentinel errors
    livekit/               LiveKit adapters (tokens, ingress, room service)
    metrics/               Prometheus instrumentation
    repository/            repository interfaces
      sqlite/              SQLite implementations, migration runner, cleanup runner
    service/               rooms, invitations, OBS delegation, Cinema, chat
    architecture/          guard tests for layering rules
    specdoc/               guard tests for the specs/ tree
specs/                   Specification tree (architecture, domains, contracts, ADRs)
web/                     React + TypeScript + Tailwind CSS (Vite)
  src/                     components, hooks, stores, services, types, utils
SECURITY.md              Security policy (threat model, rules for contributors/agents)
DEPLOY.md                Production deployment guide
run.sh                   Local development orchestrator
```

The SPA calls the same-origin JSON API. On HTTPS it connects to LiveKit through `wss://<host>/livekit`. On HTTP it uses the LiveKit URL returned by the API.

Detailed specifications live in `specs/` — start at [`specs/INDEX.md`](specs/INDEX.md).

## Prerequisites

| Tool                                                  | Version                  | Purpose                          |
| ----------------------------------------------------- | ------------------------ | -------------------------------- |
| [Redis](https://redis.io/)                            | 7+                       | LiveKit coordination store       |
| [LiveKit Server](https://docs.livekit.io/)            | 1.9 (verified with 1.9.2) | Real-time SFU                   |
| [LiveKit Ingress](https://github.com/livekit/ingress) | 1.4+                     | Stream ingest (WHIP)             |
| [Go](https://go.dev/dl/)                              | 1.26.12 or newer | Server                           |
| [Node.js](https://nodejs.org/)                        | 22.22.2+ (22.x), 24.15+ (24.x) or 26+ (lint/test tooling: `^22.22.2 \|\| ^24.15.0 \|\| >=26`; Vite 6: `^18 \|\| ^20 \|\| >=22`) | Frontend build (npm) |
| netcat (`nc`) and `lsof` | system packages | Port checks and process lookup in `run.sh` |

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
sudo apt install redis-server netcat-openbsd lsof
# For the required Go and Node.js versions, see DEPLOY.md sections 5.1 and 6.1.

# LiveKit Server
curl -sSL https://get.livekit.io | bash
```

For Ingress, build from source (see [DEPLOY.md](DEPLOY.md) section 5).

### Local Development

On a fresh checkout, prepare the embedded frontend **before** starting the server. `run.sh` builds the Go binary before it starts Vite. Run these commands from the repository root.

```bash
(cd web && npm ci && npm run build)
mkdir -p server/cmd/server/dist
cp -R web/dist/. server/cmd/server/dist/
```

Check the [development network settings](#development-localhost--lan) before starting media services. Use a dedicated development environment. The script tries to stop processes already using its ports. Back up any existing database before the [first upgrade](#database).

```bash
USE_HTTPS=false ./run.sh
```

This starts Redis (6379), LiveKit (7880), Ingress (7985), the Go API (8080) and Vite (5173). Open **http://127.0.0.1:5173** for hot reload. If Vite finds its own certificate pair, use its printed HTTPS URL instead. Ctrl+C stops tracked child processes. Redis is started as a separate daemon.

`USE_HTTPS` defaults to `true`. For `./run.sh` with that default, supply the API certificate and key at `.cert/livekit-cert.pem` and `.cert/livekit-key.pem` or override both paths. Browser HTTPS is configured separately under `web/.cert/`. Use a trusted HTTPS origin for microphone access from another machine.

#### Selective startup

```bash
./run.sh --infra      # Infrastructure only (Redis, LiveKit, Ingress)
./run.sh --server     # Server only (requires infrastructure running)
./run.sh --frontend   # Frontend dev server only
./run.sh --help       # Show help
```

#### Environment Variables

The following example overrides the development API port and log level.

```bash
SERVER_PORT=9000 LOG_LEVEL=info ./run.sh
```

| Variable              | Default                                | Description                                       |
| --------------------- | -------------------------------------- | ------------------------------------------------- |
| `DEV_HOST_IP`         | `127.0.0.1`                            | Host IP used in LiveKit/Vite URLs (LAN access)    |
| `USE_HTTPS`           | `true`                                 | Enable HTTPS for the control API and its Vite proxy target |
| `TLS_CERT_PATH`       | `./.cert/livekit-cert.pem`             | TLS certificate for the control-api               |
| `TLS_KEY_PATH`        | `./.cert/livekit-key.pem`              | TLS key for the control-api                       |
| `SERVER_PORT`         | `8080`                                 | Control API port                                  |
| `DATABASE_PATH`       | `./server/corvoicer.db`                | SQLite database path                              |
| `LIVEKIT_HOST`        | `ws://$DEV_HOST_IP:7880`               | LiveKit WebSocket URL                             |
| `LIVEKIT_API_KEY`     | `devkey`                               | LiveKit API key                                   |
| `LIVEKIT_API_SECRET`  | `secret-dev-key-min-32-characters!!`   | LiveKit API secret                                |
| `INVITE_TOKEN_SECRET` | `invite-secret-dev-key-min-32-chars!!` | HMAC secret for invites (min 32 bytes)                  |
| `ADMIN_TOKEN`         | `admin-dev-token-12345`                | Development key used only when `ADMIN_TOKENS` is unset (min 8 bytes)             |
| `ADMIN_TOKENS` | _(unset)_ | JSON array of creation keys. Setting it suppresses the local `ADMIN_TOKEN` default. |
| `ROOM_DEFAULT_TTL`    | `24h`                                  | Room lifetime (Go duration)                       |
| `LOG_LEVEL`           | `debug`                                | Log level: debug, info, warn, error               |

`run.sh` also exports `VITE_API_HOST`, `VITE_API_PORT`, `VITE_API_SECURE` and `VITE_LIVEKIT_HOST` for the Vite dev proxy (`web/vite.config.ts`).

### Manual Server Setup

When running the API alongside Vite, a placeholder file is sufficient for Go embedding. For a server that also serves the UI, [embed the built SPA](#local-development). Use these settings only for local development with the sample LiveKit configuration.

```bash
cd server

# The SPA is embedded at build time; server/cmd/server/dist must not be empty
mkdir -p cmd/server/dist
test -s cmd/server/dist/index.html || printf '<!doctype html>\n' > cmd/server/dist/index.html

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
npm ci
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

The server reads environment variables in [config.go](server/internal/config/config.go) and [admin.go](server/internal/config/admin.go). These defaults apply when starting the binary directly.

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
| `ADMIN_TOKEN` | one of the two | Single room creation key (minimum 8 bytes) |
| `ADMIN_TOKENS` | one of the two | Nonempty JSON array of unique `id` and `token` pairs. Unset `ADMIN_TOKEN` entirely. |
| `ROOM_DEFAULT_TTL`    | `24h`                                | Room time-to-live (Go duration format)                   |
| `LOG_LEVEL`           | `info`                               | Log level: `debug`, `info`, `warn`, `error`              |
| `ALLOWED_ORIGINS`     | _(empty)_                            | Origins allowed by CORS (comma-separated; validated at startup — absolute `http`/`https` origins only); empty = no CORS headers (same-origin only) |
| `TRUSTED_PROXY_CIDRS` | _(empty)_                            | CIDR networks whose `X-Real-IP` is trusted for rate-limit bucket keys (e.g. `127.0.0.1/32,::1/128` behind nginx); empty = proxy headers never trusted |

Loading fails fast when `INVITE_TOKEN_SECRET` is missing/shorter than 32 bytes, the admin key configuration is missing or invalid, `ROOM_DEFAULT_TTL` is not a valid duration, an `ALLOWED_ORIGINS` entry is not an absolute `http`/`https` origin (scheme + host, no path/query/userinfo), or a `TRUSTED_PROXY_CIDRS` entry is not valid CIDR notation.

Not configurable via environment (constants in `config.Load`): max participants per room `16`, chat retention `30` days, max messages per room `5000`.

## Network Architecture

### Development (Localhost / LAN)

The API binds to `127.0.0.1` by default. Setting `DEV_HOST_IP` to a LAN address makes `run.sh` bind the API to `0.0.0.0`. Vite listens on all addresses and the development WHIP listener binds to `0.0.0.0`. Use these development defaults only on a trusted network.

`DEV_HOST_IP` does not rewrite the YAML files. Replace the sample address `192.168.1.53` with the reachable host address in [LiveKit](deploy/config/livekit.yaml) (`rtc.node_ip` and ingress URLs) and [Ingress](deploy/config/ingress.yaml) (`ws_url` and `rtc_config.node_ip`). LiveKit has STUN disabled. Ingress includes a STUN server. Both use plain WebSocket or HTTP locally. The sample LiveKit configuration omits the webhook. To exercise automatic cleanup after OBS disconnects, configure [webhook delivery](DEPLOY.md#82-file-content) to the local API, or stop the broadcast explicitly in the app.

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

The JSON API uses `snake_case` keys and an error envelope of `{"error":{"code":"...","message":"..."}}`. Unknown fields return `400 INVALID_REQUEST`. The JSON body limit is 64 KiB (`413 PAYLOAD_TOO_LARGE`). Responses carry `X-Request-ID` matching the server log's `request_id`.

Rate limits apply per client IP. An exhausted bucket returns `429 RATE_LIMITED`. For trusted proxies configured through `TRUSTED_PROXY_CIDRS` the server uses the proxy's overwritten `X-Real-IP`, otherwise it uses the peer address.

- API routes under `/api/v1/` allow 10 requests/s with a burst of 20. Posting to `/messages` must also fit a second bucket of 1 request/s with a burst of 5, and posting to `/chat` must also fit a chat bucket of 2 requests/s with a burst of 10.
- `/health/ready` has a separate limit of 5 requests/s with a burst of 10 across all methods.
- `/health`, `/metrics` and the LiveKit webhook are exempt. The webhook caps its body at 256 KiB before signature verification.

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
| POST   | `/api/v1/rooms`                                                   | Create a room (owner). Body: `{"owner_display_name":"...","admin_token":"...","name":"...","mode":"stream"}` -> `201` |
| POST   | `/api/v1/rooms/preview` | Read-only invitation check with `invite_token`. Returns only name, mode, participant count, capacity and broadcast slot status. |
| POST   | `/api/v1/rooms/join`                                              | Join via invite. Body: `{"invite_token":"...","display_name":"..."}`           |
| POST   | `/api/v1/rooms/rejoin`                                            | Restore an existing participant session. Body: `{"participant_session_id":"..."}` |
| GET    | `/api/v1/rooms/{room_id}`                                         | Room info (`room_id`, `status`, `active_stream`, `participant_count`) |
| POST   | `/api/v1/rooms/{room_id}/leave`                                   | Leave room. Body: `{"participant_session_id":"..."}` -> `{"left": true}`       |
| POST   | `/api/v1/rooms/{room_id}/cinema` | Active Cinema session, `action: "sync"` reads a private view. [Commands and versions](specs/contracts/http-api.md) |
| POST   | `/api/v1/rooms/{room_id}/close`                                   | Owner closes the room for everyone (idempotent). Body: `{"participant_session_id":"..."}` -> `{"closed": true}`. Ends the active stream, disconnects every active participant (LiveKit `RemoveParticipant` + `left_at`). After close, join/rejoin answer `410 ROOM_UNAVAILABLE`. |
| POST   | `/api/v1/rooms/{room_id}/participants/{public_id}/mute` | Owner mute/unmute. Body: `{"participant_session_id":"<owner>","muted":true}` -> `{"ok": true}` |
| POST   | `/api/v1/rooms/{room_id}/participants/{public_id}/kick` | Owner kicks a participant (idempotent). Body: `{"participant_session_id":"<owner>"}` -> `{"kicked": true}`. Disconnects the target in LiveKit (`RemoveParticipant`) and marks the session `kicked` + `left_at`. A kicked session cannot rejoin (`403 PARTICIPANT_KICKED`); re-entry requires a fresh join with the invite token (new session). |

- Creation accepts an optional trimmed room name (up to 80 Unicode code points, no NUL) and `mode` (`stream` by default or `cinema`). Display names are trimmed and must contain 1–50 characters.
- Create, join and rejoin return `room_id`, `name`, `mode`, `expires_at`, `livekit_token` and `livekit_url`. Create also returns `invite_token`, `invite_url` and `owner_session_id`. Use the owner session ID as `participant_session_id` for subsequent actions. The API returns a `corvoicer://` invite URL. The SPA builds its own browser invitation link.
- Join and rejoin return `participant_session_id`, `role` and `muted_by_owner`. Rejoin also returns `display_name`. Join can include `active_stream` with a slot ID and state. Rejoin includes it only for the current broadcaster's own slot. Neither returns a WHIP key. The public room summary exposes only a boolean for slot occupancy.
- Leaving as the owner or assigned broadcaster cancels the assignment and initiates broadcast cleanup. A confirmed exit can precede completion of Ingress deletion.

### Streams (OBS over WHIP)

| Method | Path                                   | Description                                                                          |
| ------ | -------------------------------------- | ------------------------------------------------------------------------------------ |
| POST | `/api/v1/rooms/{room_id}/stream/delegation` | Sync or change OBS control. JSON fields are `participant_session_id`, `action` (sync, offer, accept, decline, revoke), `version` for mutations and public `target_id` for offers. |
| POST | `/api/v1/rooms/{room_id}/stream/start` | Send `participant_session_id` and the current assignment `version`. Only the controlling owner may omit the version. Returns `stream_session_id`, `whip_url`, `whip_bearer_token`, `ingress_id` and `ingress_participant_identity`. |
| POST   | `/api/v1/rooms/{room_id}/stream/stop`  | Stop streaming (broadcaster). Body: `{"participant_session_id":"...","stream_session_id":"..."}` -> `{"stopped": true}` |

The slot stays reserved until LiveKit confirms deletion or absence of the old Ingress. A failed deletion retries every ten seconds. Each preparation gives a fresh key.

### Messages

| Method | Path                                                 | Description                                                                            |
| ------ | ---------------------------------------------------- | -------------------------------------------------------------------------------------- |
| POST   | `/api/v1/rooms/{room_id}/messages`                   | Send message. Body: `{"participant_session_id":"...","client_message_id":"...","text":"..."}` -> `201` `message_id`, `persisted_at` |
| POST   | `/api/v1/rooms/{room_id}/chat` | Active session required. Send `participant_session_id` and an `action` in JSON. |

`GET /api/v1/rooms/{room_id}/messages` returns `410 UPDATE_REQUIRED`. Use `history`, `search`, `context`, `sync`, `react`, `pin`, `edit` or `delete` as described in the [HTTP contract](specs/contracts/http-api.md). The optional send fields `reply_to` and `mention_id` identify a message and a public participant in the room. Use the public LiveKit identity as the moderation target. Keep the private requester ID in the body.

Text is 1-2000 characters (counted as UTF-8 runes). A retry with the same room, active sender, `client_message_id`, references and unchanged original text returns the original receipt. Conflicting reuse returns `409 MESSAGE_ID_CONFLICT`.

### Webhook

| Method | Path                          | Description                                                                      |
| ------ | ----------------------------- | -------------------------------------------------------------------------------- |
| POST   | `/api/v1/webhook/livekit`     | LiveKit webhook (signature verified with `LIVEKIT_API_KEY`/`LIVEKIT_API_SECRET`). Handles `ingress_ended` for `stream:<room_id>` identities; always answers `200` |

### Error Codes

Use the HTTP status and `error.code` together. For example, `409 ROOM_FULL` allows a later rejoin, `409 BROADCAST_CHANGED` and `409 CINEMA_VERSION` require a fresh view, and `409 MESSAGE_ID_CONFLICT` signals conflicting reuse of a chat ID. `403 PARTICIPANT_KICKED` and `410 ROOM_UNAVAILABLE` end session recovery. See the [HTTP contract](specs/contracts/http-api.md) for action-specific errors.

## Development

### Server

Prepare the [embedded SPA](#local-development) before building or testing the server. To run locally with debug logging, use the development settings below.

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

`go test ./...` includes guard suites that fail on structural drift: layering rules (`internal/architecture`), spec structure (`internal/specdoc`), Go↔TS wire-type sync (`internal/api/handlers`), config defaults/constants (`internal/config`), schema contract (`internal/repository/sqlite`), plus service rules and integration tests for room access, chat, Cinema, delegation and recovery. Browser checks run outside `go test ./...`: the LiveKit probes ran from the repo root on macOS 27.3 arm64 against a current SPA in `server/cmd/server/dist/` with Go, Redis, LiveKit Server and (for the media probe) Ingress in `PATH`, a `playwright` package resolvable through `NODE_PATH`, and ports 16389, 17880, 17881, 18084, 17985 plus media ranges 52200–52248 and 52300–52348 free; each probe starts and stops its own server, keys, SQLite database and room and prints only statuses, match flags, events and counters. The chat probe reconciles one message across the LiveKit text stream and the REST history in both arrival orders, after a forced POST failure and a repeated write; the media probe publishes a synthetic 430 Hz microphone plus a WHIP Ingress source (850 Hz tone, 320×180 video) and compares `inbound-rtp.bytesReceived` deltas while the listener switches between playing and watching and after `simulateScenario('full-reconnect')`; the stability probe opens 16 clients of one Cinema room behind one IP, measures background requests over 21 s and injects HTTP 429 on `/rejoin` and `/leave` to check retry, session restore and saved-record cleanup. Local speech was checked on a page that tries to speak "Проверка звука" two seconds after load, in a hidden tab and with a game in focus. Human and device acceptance stays open: Windows TTS, a physical Bluetooth headset, a screen reader and a real 200% zoom.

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

These examples assume local HTTP with the single development key. Replace angle-bracket placeholders with values from the previous responses. Keep responses containing credentials private.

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
curl -X POST 'http://localhost:8080/api/v1/rooms/<room_id>/messages' \
  -H 'Content-Type: application/json' \
  -d '{"participant_session_id": "<session>", "client_message_id": "m-1", "text": "hello"}'
```

## Hosting and joining

Hover over an icon or focus it with Tab to see the action and its assigned shortcut, if any. The gear opens Settings. The top toolbar groups the view selector, guest invitations, chat and people, display settings, and exit actions. When the side panel is collapsed, the chat icon shows unread messages up to **99+**. Hover or focus to see the full count.

The bottom toolbar groups voice controls, sound settings, and shortcuts with connection diagnostics. The keyboard opens **Shortcuts** and the signal bars open connection details. Broadcast status, handoff and OBS controls appear together.

Use **Create Room** with a single creation key. A room has an optional name (up to 80 Unicode characters) and a fixed mode. Create, join and rejoin return `name`, `mode` and UTC `expires_at`. The **Invite** link icon copies a guest link and briefly changes to a check mark. Open the adjacent **•••** menu for the code, manual copy or expiry. Paste a code or same-origin link into **Join with Invite**. Preview does not take a seat. The microphone stays off until you enable it.

- In **Stream**, **Playing** keeps voice chat available and skips incoming broadcast video and audio. You can still broadcast through OBS. **Watching** receives the broadcast. When you switch from Playing to Watching, choose video with or without sound. Reloading the same session restores your last view. The host and returning broadcaster start with broadcast audio muted.
- **Cinema** starts with event sounds and automatic ducking off. **Mixer** changes the current mode's volumes, sounds and ducking. Personal mute and individual levels last until the end of the session. **Settings** changes language and chat size or removes saved preferences.
- Configure exactly one of `ADMIN_TOKEN` or `ADMIN_TOKENS`. The latter is a nonempty JSON array of objects with unique `id` and `token` strings. Each key must be at least 8 bytes. See [key rotation](DEPLOY.md#73-generate-admin_token). With a list set, `run.sh` skips the single-key default. Changing the list requires restarting the server and preserves existing room sessions.

### Recovering a session

- After a network failure, HTTP 429 or a server error, the client tries up to three times with waits of one and two seconds. **Retry connection** starts a new round. A full room goes straight to manual retry. A closed or expired room or a kick ends recovery. Saved OBS settings are available only after the server confirms the same broadcast.
- **Leave** disconnects voice immediately. If exit is unconfirmed, stop OBS yourself and use **Retry exit**. While browser storage is available, reloading resumes only the exit request, even with an invite link. **Forget session** discards local access and cancels retries. It cannot stop OBS or close the room.

### Watching and broadcasting

- **Chat** and **People** share a collapsible panel. Drag the divider or focus it and use Left/Right. Enter restores the default width. Unread messages accumulate while the panel is closed or you read earlier history. Use the down arrow to jump to the end.
- **Theater** enlarges the picture in the tab. Enable automatic theater in Settings if desired. Double-click video or press F for fullscreen. C opens chat. Use **Overlays** to show speakers and recent messages, filter by `@name` or hide them. Cinema starts with only an unread count. Esc returns to the previous view.
- Scroll over broadcast volume for 5% steps. **Pause viewing** leaves voice and messages available. **Return to live** skips the missed part. **Picture in picture** appears on supported browsers and leaves sound in the original tab.
- In **People**, the owner can mute voice and speech with the microphone icon or remove a participant with the person and cross icon. To hand over OBS, stop your broadcast, choose the broadcast icon beside the participant and confirm **Send offer**. Until the member accepts or declines, nobody can prepare. After acceptance only that member controls OBS. The owner still runs the film, moderates and closes the room. No admin token is needed to accept.
- **Revoke access** stops the broadcast and retires its key. Leaving as owner or delegate, removing the delegate or finishing the film also cancels the assignment. Ordinary stop and brief connection loss preserve it. After reconnect, wait for the permissions check. If the key is unavailable, stop and prepare again.
- The current broadcaster opens **Set up OBS** and chooses **Prepare broadcast**. Capture the game or film audio separately, excluding the room. In OBS choose WHIP, copy **WHIP URL** into Server and **Bearer Token** into its own field, then start streaming manually. Keep the token private. Closing the wizard keeps the slot reserved. **Cancel preparation** releases it.
- **Manage broadcast** lets the broadcaster check video silently even while Playing. If stopping fails, check the slot and retry. Leaving as host ends the broadcast. **Close for everyone** also ends the room and invitation.
- Select the connection indicator to inspect local media statistics. **Copy diagnostics…** previews a snapshot. **Copy report** copies that snapshot to the clipboard. No automatic upload occurs.

### Film night in Cinema

- Open **Prepare film** to propose a title or check readiness. In the lobby, use **Test sound**. Guests can change their answer. The host can start the ten-second countdown, confirm starting without everyone or cancel it. The broadcaster starts or resumes the film manually in the source. When OBS is delegated, the owner coordinates the countdown and break with that person.
- Use **Film session** for individual status and the roster. **Playback problem** offers local checks and a private report to the host. **Request break** can be withdrawn. The host can answer **After this scene** and choose a 5, 10 or 15 minute break. The broadcaster pauses the source manually. Mark yourself back when ready. At zero everyone waits for the host to start a new countdown.
- Reactions near the top of the player are optional and temporary. **Next film** opens a poll. Change your vote until the host closes it. The host resolves ties. **End film** stops the broadcast and keeps the room open for discussion. Closing the room ends access for everyone.

### Chat in Stream and Cinema

- Choose **•••** on a saved message to reply or react. Select a reaction again to undo it. Type `@` and choose a numbered participant to address a namesake. **Mixer → Mentions** controls its sound separately. **Overlays → Mentions only** filters full-screen notices.
- Use the magnifying glass above the message field to **Search room history** across retained pages. Open a result or quote to see nearby messages while keeping your place. The owner can replace or remove the room pin. Use the pushpin icon to collapse or expand it locally.
- Only the author can edit or confirm deletion. Deleted text disappears from results, quotes, the pin and pending speech after synchronization. People may already have read or heard it. Spoilers hide text in the UI and are not an access control.

### Accessible communication

- **Chat** grows to five lines. The **?** button beside search opens the shortcut and formatting guide. The ↵ mark shows which send button Enter activates. Enter sends text, Shift+Enter inserts a newline, Ctrl/⌘+Enter requests local speech. **Speak my messages** swaps the two send shortcuts. Use `||spoiler||` for hidden text. Speech requests need readable text up to 160 characters. Links and spoilers stay silent. **Phrases** stores edits in memory until you leave or reload. If a send fails, retry live delivery or saving separately.
- **Speech** reads all new marked messages from other people by default. Under **Read marked messages**, choose **Off** or **Selected people only**. Leaving or reloading restores **All marked messages**. You can also adjust the local voice, language, speed, name and volume. Test the voice before switching to a game. The browser may block background speech. Install a matching system voice if none is available. You can also read a short message once. An owner mute covers both voice and speech requests. Text stays available.
- The **Microphone** button next to the headphones shows a slashed mic when muted, a solid mic on teal when live and a lock when the host has muted you. Hover or focus to see the action and shortcut.
- Open **Audio** to choose a microphone, adjust noise suppression and echo cancellation, or test the input level. You can switch devices while speaking. Mute first to change processing. **Test sound** checks output without microphone access. The separate microphone meter stays local. Media output selection depends on browser permissions. Speech uses the system output.
- **Shortcuts** lets you remap or disable commands. Defaults are M for microphone, D for deafen, C for chat, F for fullscreen, T for theater and ? for help. V and up/down control broadcast sound with the player focused. Enable push-to-talk to hold P or the on-screen button. Switching to another window releases it.

## Database

**Upgrade warning** — On first startup with migration 007 all previous rooms close and sessions are revoked. Old messages keep their authors until normal expiry or retention cleanup. Follow the [upgrade procedure](DEPLOY.md#chat-upgrade-and-smoke-test) before restarting, then reload tabs and create fresh invitations.

Migration 009 preserves chat insertion order across edits, search, pagination and reload. After a restart, incomplete OBS preparations are reconciled with LiveKit before the slot is reused.

The server uses SQLite (`modernc.org/sqlite`, WAL mode). The schema is applied automatically on startup via migrations embedded from `server/cmd/server/migrations/` (current versions: `001_initial_schema`, `002_drop_source_columns`, `003_add_muted_by_owner`, `004_add_kicked`, `005_room_details`, `006_cinema`, `007_chat`, `008_delegation`, `009_chat_sequence`); applied versions are recorded in `schema_migrations`.

Tables: `rooms`, `participant_sessions`, `stream_sessions`, `chat_messages`, `cinema_sessions`, `chat_pins`, `chat_reactions` (plus `schema_migrations`).

Every five minutes cleanup deletes expired rooms whose broadcast slot is free and purges chat older than 30 days. An expired room with a reserved slot waits for broadcast cleanup. Inserts trim history to the newest 5000 messages per room by `sequence`.

## Specifications

Specifications live in [`specs/`](specs/INDEX.md): architecture (layers, data flow, security model, network topology, product scope), domains (rooms, participants, streaming, voice, chat, Cinema), contracts (HTTP API, LiveKit, persistence, web server) and ADRs (`specs/decisions/`). Format and update rules are in [`specs/META.md`](specs/META.md).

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
npm ci                     # Install locked dependencies
npm run dev                # Dev server with hot reload
npm run build              # Production build (tsc + vite build)
npx tsc --noEmit           # Typecheck only
npm run lint               # ESLint
npm test                   # Vitest
```
