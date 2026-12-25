# Security Policy

> **This is a security *policy*, not an audit report.** It defines the project's threat model and the secure coding rules every contributor and coding agent must follow. It does **not** record whether the current codebase complies with these rules — compliance verification belongs in code review, audits, or the issue tracker, never in this file.

## Supported Versions

The project is in early development. Currently only the `main` branch receives security updates.
No tagged releases or versioned security support exists yet.

| Version | Supported          |
| ------- | ------------------ |
| main    | :white_check_mark: |
| < main  | :x:                |

## Reporting a Vulnerability

**Do NOT open public GitHub issues for security vulnerabilities.**

If you discover a security vulnerability, please report it privately to the project maintainer.

**Response SLA (best effort):**

- Acknowledgment: within 72 hours
- Triage & severity assessment: within 7 business days
- Fix timeline: Critical — 14 days, High — 30 days, Medium — 90 days

**Disclosure policy:** Coordinated disclosure. We request a 90-day embargo
before public disclosure. We credit reporters in release notes unless they
prefer anonymity.

**Bug bounty:** Not applicable at this stage.

---

## Threat Model

### Assets

| Asset                            | Sensitivity | Description                                                                                            |
| -------------------------------- | ----------- | ------------------------------------------------------------------------------------------------------ |
| INVITE_TOKEN_SECRET              | Critical    | HMAC-SHA256 signing key for invite tokens. Compromise allows forging valid invite tokens.              |
| ADMIN_TOKEN                      | Critical    | Shared secret for room creation. Compromise allows unauthorized room creation.                         |
| LIVEKIT_API_SECRET               | Critical    | LiveKit server API secret. Compromise allows forging LiveKit JWT tokens and controlling LiveKit rooms. |
| LiveKit JWT access tokens        | High        | Generated per-participant, 1-hour validity. Grant room join and video capabilities.                    |
| Invite tokens                    | High        | Signed tokens granting room access. Transiently present in invite-link URLs (`?token=` query, `#token=` fragment) and shown in the creator's sidebar. |
| Participant session IDs          | High        | UUIDs used as bearer-equivalent credentials for rejoin, leave, stream control, chat, and owner moderation (mute, kick, room close).       |
| Chat messages                    | High        | User-generated text persisted in SQLite. May contain PII or sensitive discussion.                      |
| WHIP stream keys / bearer tokens | High        | Tokens used by OBS/broadcasters to push video streams via WHIP ingress.                                |
| Display names                    | Medium      | User-chosen names, up to 50 characters. Low PII risk.                                                  |
| Room IDs                         | Medium      | UUIDs identifying rooms. Exposed in API responses and URLs.                                            |
| Application configuration        | Medium      | Internal IPs, ports, DB path. Not directly exposed but visible in deployment configs.                  |
| Access logs (remote_addr)        | Medium      | Request logs include client IP addresses.                                                              |

### Threat Actors

- **Opportunistic attacker** — Automated scanners probing for open endpoints, weak authentication, known vulnerabilities.
- **Malicious participant** — A user who has joined a room legitimately and attempts to escalate privileges (impersonate owner, hijack stream, spam chat).
- **Passive observer** — An attacker who obtains a valid participant session ID or room ID and reads room info, chat history, or attempts rejoin.
- **Compromised supply chain** — A malicious or vulnerable dependency in the Go module or npm dependency tree.
- **AI coding agent (misconfigured)** — An autonomous coding agent with insufficient security constraints introducing vulnerabilities.

### Attack Surface

#### REST API Endpoints (Go server, `server/internal/api/handlers/`)

| Endpoint                                                                  | Auth                                              | Method                           | Risk                                                                                                                  |
| ------------------------------------------------------------------------- | ------------------------------------------------- | -------------------------------- | --------------------------------------------------------------------------------------------------------------------- |
| `GET /health`                                                             | None                                              | Any                              | Low — returns static JSON.                                                                                            |
| `GET /health/ready`                                                       | None                                              | Any                              | Low — readiness check (SQLite ping + LiveKit API reachability); the body reports per-check `ok`/`unavailable` only, never internal error details. Rate-limited by its own generous bucket (5 req/s, burst 10 per client, every method — the `GET` route also serves `HEAD`) so floods cannot drive unbounded dependency checks; the standard deployment additionally answers `404` at Nginx (same-host probing only, like `/metrics`). |
| `GET /metrics`                                                            | None                                              | Any                              | Low — Prometheus exposition (counters, gauges, Go runtime; no user data, no secrets). Reveals traffic levels, so it must not be proxied to the Internet: the standard deployment binds the server to `127.0.0.1` and Nginx answers `404` for `/metrics` (DEPLOY.md). |
| `POST /api/v1/auth/validate-admin-token`                                  | None (validates admin token payload)              | Public                           | Medium — token oracle; uses constant-time compare but reveals validity. Rate-limited (429 after the per-client burst).  |
| `POST /api/v1/rooms`                                                      | Admin token (constant-time)                       | Owner only                       | Medium — room creation with admin token.                                                                              |
| `POST /api/v1/rooms/join`                                                 | Invite token (HMAC-signed)                        | Member                           | Medium — room join with invite token.                                                                                 |
| `POST /api/v1/rooms/rejoin`                                               | Participant session ID                            | Rejoining participant            | **High** — no additional authentication beyond knowing a UUID.                                                        |
| `GET /api/v1/rooms/{room_id}`                                             | **None**                                          | Public                           | **High** — exposes room status, participant count, and active broadcaster session ID to anyone who knows the room ID. |
| `POST /api/v1/rooms/{room_id}/leave`                                      | Participant session ID                            | Leaving participant              | Medium.                                                                                                               |
| `POST /api/v1/rooms/{room_id}/close`                                     | Owner session ID check                            | Owner only                       | Medium — closes the room, ends the active stream and disconnects every participant (including the requester); idempotent. |
| `POST /api/v1/rooms/{room_id}/participants/{participant_session_id}/mute` | Owner session ID check                            | Owner only                       | Medium — owner mutes/unmutes participants.                                                                            |
| `POST /api/v1/rooms/{room_id}/participants/{participant_session_id}/kick` | Owner session ID check                            | Owner only                       | Medium — owner kicks a participant: disconnects them in LiveKit (`RemoveParticipant`) and marks the session `kicked = 1` with `left_at`; a kicked session can no longer rejoin (`403 PARTICIPANT_KICKED`), only a fresh join with the invite token creates a new session. |
| `POST /api/v1/rooms/{room_id}/stream/start`                               | Owner session ID check                            | Owner only                       | Medium — creates WHIP ingress.                                                                                        |
| `POST /api/v1/rooms/{room_id}/stream/stop`                                | Broadcaster session ID check                      | Broadcaster only                 | Medium — stops stream.                                                                                                |
| `POST /api/v1/rooms/{room_id}/messages`                                   | Participant session ID (must be an active member) | Any valid participant session ID | **High** — anyone with a valid, active session ID of that room can post messages.                                     |
| `GET /api/v1/rooms/{room_id}/messages`                                    | **None**                                          | Public                           | **High** — chat history is publicly readable by anyone who knows the room ID.                                         |
| `POST /api/v1/webhook/livekit`                                            | LiveKit webhook JWT signature                     | LiveKit Server                   | Medium — inbound webhook; the request body is capped at 256 KiB *before* the signature check (the LiveKit verifier buffers the whole payload in memory, so the cap bounds the pre-verification cost of anonymous requests; oversized bodies are rejected like signature failures, answered `200` without processing), then the signature is verified via the LiveKit API secret before processing `ingress_ended` events. Nginx rejects bodies over 256 KiB at the edge as well. |
| `GET /` (and static asset paths)                                          | None                                              | Public                           | Low — serves the embedded SPA bundle; `spaHandler` falls back to `index.html` for unknown paths.                        |

#### Real-time Channels

| Service                                     | Exposure                        | Notes                                                        |
| ------------------------------------------- | ------------------------------- | ------------------------------------------------------------ |
| LiveKit WebSocket (`/livekit` on port 7880) | All participants with valid JWT | JWT signed by server, 1-hour validity. No origin validation. |
| LiveKit WHIP Ingress (port 7985)            | Broadcaster with stream key     | Stream key is the bearer token from WHIP ingress creation.   |

#### Other Entry Points

- Environment variables read at startup (`server/internal/config/config.go`)
- CLI arguments: none; all config via env vars
- CI/CD: `.github/workflows/ci.yml` (GitHub Actions). Go job: `gofmt -l`, `go vet ./...`, `go test ./...`, `go build ./cmd/server/`, `govulncheck ./...`. Web job: `npm ci`, `npx tsc --noEmit`, `npm run lint`, `npm test`, `npm run build`, `npm audit --audit-level=high`. The `govulncheck` and `npm audit` steps are blocking gates.
- File system: SQLite database file (`DATABASE_PATH`, default `./corvoicer.db`)

### Trust Boundaries

```
┌──────────────────────────────────────────────────────────────┐
│  Internet / LAN (Untrusted)                                  │
│  - Browsers, OBS clients, scanners                           │
└──────────┬──────────────────────────────────────┬────────────┘
           │ HTTPS (TLS 1.2+)                     │ WebSocket / WHIP
           │ Nginx reverse proxy                  │ (LiveKit native)
┌──────────▼──────────────────────────────────────▼────────────┐
│  Edge / DMZ (Nginx in production, Vite proxy in dev)        │
│  - TLS termination, security headers                        │
└──────────────────────┬──────────────────────────────────────┘
                       │ HTTP reverse proxy / same-origin
┌──────────────────────▼──────────────────────────────────────┐
│  Corvoicer Control API Server (Go)                          │
│  - REST handlers: authz checks, input validation            │
│  - LiveKit SDK: token generation, ingress control           │
│  - LiveKit webhook receiver (signature-verified)            │
│  - SPA serving: embedded static files                      │
└──────────────────────┬──────────────┬───────────────────────┘
                       │ SQLite       │ LiveKit API (internal)
                       │ (WAL mode,   │
                       │ foreign keys)│
┌──────────────────────▼──────────────▼───────────────────────┐
│  Data Layer                                                 │
│  - SQLite: rooms, participants, streams, messages           │
│  - LiveKit Server + Redis: real-time media & signaling     │
└─────────────────────────────────────────────────────────────┘
```

### Known Risks & Accepted Trade-offs

| Risk                                                                | Severity | Rationale / Mitigation                                                                                                                                                                          |
| ------------------------------------------------------------------- | -------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Rate limiting keys by client address, trusting `X-Real-IP` only from configured proxies | Medium   | Per-client token buckets (10 req/s general, 1 req/s messages, 5 req/s readiness) protect `/api/v1/` and `/health/ready` (`server/internal/api/middleware/ratelimit.go`). The key is the `RemoteAddr` host; proxy headers from arbitrary peers are ignored (forgeable). `TRUSTED_PROXY_CIDRS` (default empty) lists proxy networks whose `X-Real-IP` — which the proxy must overwrite with the real client address on every proxied request (the standard nginx config sets `X-Real-IP $remote_addr` at the server level, so every proxied location inherits it — `DEPLOY.md` section 12.3) — is used as the key instead, restoring per-client buckets behind a reverse proxy; a malformed or missing header falls back to the peer address. Without it behind a proxy, all proxied clients share one bucket (aggregate limits). Edge-level per-client limits (e.g. nginx `limit_req`) remain an optional addition — the application never depends on them. |
| Participant session IDs are UUIDs with no additional authentication | High     | Rejoin, leave, stream control, and chat posting rely solely on knowing a session ID. If a UUID leaks (e.g., browser devtools, logs, shared URLs), an attacker can impersonate that participant. |
| Room info and chat history are publicly accessible                  | Medium   | Any attacker who obtains a room ID can enumerate room status, participant counts, and chat history.                                                                                             |
| `localStorage` persists participant session data                    | Medium   | `web/src/stores/roomStore.ts` (`corvoicer_session`). Any script execution in the SPA context (XSS) can read session data and join/leave rooms.                                                  |
| Default LiveKit dev secrets in `run.sh`                             | Low      | `run.sh` ships development defaults for local use only. NOT for production.                                                                                                                      |
| No CSRF protection                                                  | Low      | The API uses JSON bodies (not form submissions), which is inherently CSRF-resistant, but a defense-in-depth measure (CSRF token or SameSite cookies) is advisable.                               |
| Logging includes client IP addresses                                | Low      | `server/internal/api/middleware/logger.go` logs `remote` IP. Acceptable for operational purposes but note under privacy regulations.                                                          |
| Single SQLite connection (`SetMaxOpenConns(1)`)                     | Low      | Acceptable for single-binary deployment but limits concurrent write throughput. Mitigated by WAL mode.                                                                                          |
| Invite tokens in shared links (`?token=` / `#token=`)              | Medium   | `web/src/utils/inviteLink.ts` reads the token from the URL (`?token=` first, `#token=` fallback) and removes the parameter with `history.replaceState` after reading, but the raw token can still appear in browser history, access/proxy logs of the initial request and outgoing referrer headers; anyone holding the link can join until the token/room expires. Tokens are room-scoped and TTL-bounded, and the raw-token copy flow remains available. |

---

## Security Architecture

### Authentication & Authorization

**Room creation** — Requires `admin_token` in request body, compared using `crypto/subtle.ConstantTimeCompare` to prevent timing attacks (`server/internal/api/handlers/rooms.go`). The admin token must be at least 8 characters (`server/internal/config/config.go`).

**Room joining** — Requires an invite token generated by the server. Tokens are HMAC-SHA256 signed with the `INVITE_TOKEN_SECRET` and embed an expiry timestamp. Token hashes are stored in the database, not raw tokens (`server/internal/service/invite.go`). The secret must be at least 32 bytes (`server/internal/config/config.go`). Creators share the token either as an invite link (`${origin}${pathname}?token=<url-encoded token>`) or as the raw token; the SPA reads `?token=` (then `#token=`) on load, prefills the join form and removes the parameter from the address bar with `history.replaceState` (`web/src/utils/inviteLink.ts`).

**Participant identification** — After joining, participants receive a UUID session ID used for all subsequent operations (rejoin, leave, stream control, chat, room close and moderation for the owner). No additional Bearer token or session cookie is enforced.

**Authorization model** — Two roles: `owner` and `member` (`server/internal/domain/participant.go`). The owner can mute and kick other participants, start streams, and close the room. The broadcaster (owner who started the stream) can stop it.

**LiveKit authentication** — The server generates LiveKit JWT access tokens with 1-hour validity using the LiveKit API secret (`server/internal/livekit/tokens.go`). Tokens grant room join and video capabilities.

**Webhook authentication** — `POST /api/v1/webhook/livekit` verifies the LiveKit webhook signature against `LIVEKIT_API_KEY`/`LIVEKIT_API_SECRET` before processing `ingress_ended` events (`server/cmd/server/main.go`, `webhook.ReceiveWebhookEvent`); invalid-signature payloads are ignored.

### Data Protection

**Encryption in transit** — The server supports HTTPS when `TLS_CERT_PATH` and `TLS_KEY_PATH` are configured (`server/cmd/server/main.go`). In production, Nginx handles TLS termination with Let's Encrypt certificates (see `DEPLOY.md`).

**Encryption at rest** — SQLite database is stored as a plain file. No field-level or file-level encryption is implemented. Secrets (invite token hashes, not tokens themselves) live in the same SQLite file.

**PII handling** — Display names (up to 50 chars) and chat messages are the only user-generated content persisted. There is no automated anonymization or pseudonymization.

**Data retention** — Rooms and chat messages are subject to automatic cleanup via background goroutine (`server/internal/repository/sqlite/cleanup.go`):

- Expired rooms (past `expires_at`) are deleted every 5 minutes.
- Chat messages older than `ChatRetentionDays` (default 30 days) are deleted.
- Chat messages per room are capped at `ChatMaxPerRoom` (default 5000).

**Backup** — The production deployment guide (`DEPLOY.md`) recommends backing up the SQLite database file.

### Secret Management

All secrets are provided via environment variables at startup. No secret manager integration (Vault, KMS) is currently used.

| Secret                   | Env Var               | Min Length   | Notes                                 |
| ------------------------ | --------------------- | ------------ | ------------------------------------- |
| Invite token signing key | `INVITE_TOKEN_SECRET` | 32 bytes     | Used for HMAC-SHA256. Must be random. |
| Admin token              | `ADMIN_TOKEN`         | 8 characters | Shared secret for room creation.      |
| LiveKit API key          | `LIVEKIT_API_KEY`     | —            | LiveKit server API key.               |
| LiveKit API secret       | `LIVEKIT_API_SECRET`  | —            | LiveKit server API secret.            |

Secret generation guidance (from `DEPLOY.md`):

```bash
openssl rand -base64 32   # INVITE_TOKEN_SECRET
openssl rand -base64 32   # ADMIN_TOKEN
openssl rand -base64 32   # LIVEKIT_API_KEY / LIVEKIT_API_SECRET
```

**Secrets MUST NEVER appear in:**

- Source code (enforced by `.gitignore` for `.env`)
- Log output
- Error messages returned to clients
- Commit messages or pull request descriptions
- CI/CD output

### Dependency Management

**Go (`server/go.mod`):** 4 direct dependencies and 79 indirect requirements in `go.mod`; `go list -m all` resolves 219 modules in the full build list. `go.sum` provides checksum verification.

Direct dependencies:

- `github.com/google/uuid` v1.6.0 — UUID generation
- `github.com/livekit/protocol` v1.56.0 — LiveKit protocol definitions
- `github.com/livekit/server-sdk-go/v2` v2.20.1 — LiveKit server SDK
- `modernc.org/sqlite` v1.46.1 — Pure-Go SQLite driver

**npm (`web/package.json`):** 6 direct dependencies (React, LiveKit client, Zustand, emoji-mart) + Vite/TypeScript/Tailwind toolchain devDependencies. `package-lock.json` provides version pinning.

**Supply-chain rules:**

- All dependencies MUST be pinned with lockfiles (`go.sum`, `package-lock.json`).
- Run vulnerability scanning before releases and on dependency changes:

```bash
# Go vulnerability scanning
cd server && go run golang.org/x/vuln/cmd/govulncheck@latest ./...

# npm vulnerability scanning
cd web && npm audit
```

- Review dependency changelogs before upgrading.
- Prefer well-known, audited libraries for security-critical functions (LiveKit SDK, Go stdlib crypto).
- Changes to `server/go.mod`, `server/go.sum`, `web/package.json`, or `web/package-lock.json` require review.

### Logging, Monitoring & Incident Response

**Logging** — The server uses structured JSON logging via `log/slog` (`server/cmd/server/main.go`). The logger middleware records: HTTP method, path, status code, duration, remote address and request id (`server/internal/api/middleware/logger.go`); every response carries a server-generated `X-Request-ID` header whose value equals the logged `request_id`, so any client-reported incident can be matched to its log lines. The panic recovery middleware logs stack traces (with the request id) on crash (`server/internal/api/middleware/recovery.go`).

**What is logged:**

- All HTTP requests (method, path, status, duration, remote IP, request id) — including rate-limited `429` responses
- Server startup and shutdown events
- Database open/ping status
- Readiness probe failures (`/health/ready` 503s: which dependency failed and why, server-side only)
- Panic recovery with full stack traces
- Cleanup operations (expired room/message deletions)
- Stream start errors with room ID context
- LiveKit webhook signature failures and dead-stream cleanup

**What MUST NOT be logged:**

- Secrets (admin token, invite token secret, LiveKit API secret)
- Invite tokens
- LiveKit JWT tokens
- WHIP stream keys
- Chat message text content
- Full request bodies

**Monitoring —** The server exposes three operational endpoints, all unauthenticated and outside `/api/v1/`: `GET /health` (liveness), `GET /health/ready` (readiness — SQLite ping + LiveKit API reachability, `200`/`503`) and `GET /metrics` (Prometheus exposition: request counters and latency histogram, webhook event/error counters, cleanup statistics, active room/participant/stream gauges, and standard Go runtime/process metrics). No alerting configuration ships in the repository; `DEPLOY.md` section 17 documents a reference Prometheus setup with alert rules (sustained 5xx rate, webhook errors, sustained `/health/ready` 503s, cleanup errors) and keeps `/metrics` unreachable from the Internet.

**Incident response —** No formal incident response plan exists. In case of a security incident:

1. Stop affected services.
2. Rotate all secrets (`INVITE_TOKEN_SECRET`, `ADMIN_TOKEN`, `LIVEKIT_API_SECRET`).
3. Preserve logs and database files for forensic analysis.
4. Identify the attack vector and close it.
5. Restore from backup if data integrity is compromised.

---

## Agentic Application Security

Not applicable: Corvoicer contains no AI agents, tool/function-calling, LLM SDKs, MCP servers, or agent memory stores. The OWASP Top 10 for Agentic Applications (ASI01–ASI10) section is therefore omitted; AI coding agents contributing to this repository are governed by the **Rules for AI Coding Agents** section below.

---

## Secure Coding Guidelines

These guidelines apply to ALL contributors: human developers, code reviewers, and AI/LLM coding agents.

### Input Validation

- Validate all external input at API boundaries. Use `api.DecodeJSON` which sets `DisallowUnknownFields` and caps request bodies at 64 KiB via `http.MaxBytesReader` — larger bodies are answered `413 PAYLOAD_TOO_LARGE` (`server/internal/api/request.go`).
- Display names: 1–50 characters, validated in handler (`server/internal/api/handlers/rooms.go`).
- Message text: 1–2000 characters, validated in service layer (`server/internal/service/message.go`).
- Chat message limit: max 100 per query, enforced in handler (`server/internal/api/handlers/messages.go`).
- Admin token: minimum 8 characters at config load (`server/internal/config/config.go`).
- Invite token secret: minimum 32 bytes at config load (`server/internal/config/config.go`).
- Room default TTL: validates duration format, defaults to 24h (`server/internal/config/config.go`).
- Never trust client-side validation alone.
- Use allowlists over denylists wherever possible.

### Output Encoding & Injection Prevention

- **SQL:** All database queries use parameterized statements with `?` placeholders. NEVER construct SQL via string concatenation, `fmt.Sprintf`, or template interpolation.
- **XSS:** The SPA uses React which auto-escapes JSX content by default. NEVER use `dangerouslySetInnerHTML`.
- **JSON responses:** Use `api.WriteJSON` for all responses. Error messages returned to clients must not expose internal details.
- **URL path values:** `r.PathValue()` values are used in DB queries via parameterized statements only.

### Authentication & Session Security

- **Token comparison:** ALWAYS use `crypto/subtle.ConstantTimeCompare` for secret comparison — not `==` or `strings.EqualFold`.
- **Token generation:** Use HMAC-SHA256 for invite token signing (`server/internal/service/invite.go`). Include expiry timestamps in signed payloads. Compare HMAC signatures with `hmac.Equal`.
- **Session IDs:** Participant session IDs are UUIDv4 from `github.com/google/uuid`. They serve as bearer-equivalent credentials. Future hardening should add a separate authentication mechanism.
- **LiveKit tokens:** Generated with 1-hour validity (`server/internal/livekit/tokens.go`). Grant minimum necessary capabilities (room join + video).
- **Invite tokens:** Signed with expiry. Token hash stored in DB, not the raw token.
- **Webhook verification:** ALWAYS verify the LiveKit webhook signature before acting on webhook payloads.

### Cryptography

- Use Go standard library `crypto/*` packages. NEVER implement custom cryptographic algorithms.
- HMAC: Use `crypto/hmac` with SHA-256, NOT SHA-1 or MD5.
- Hashing: Use `crypto/sha256` for token hashing.
- Constant-time comparison: Use `crypto/subtle.ConstantTimeCompare` for secret comparison.
- Randomness: Use `crypto/rand` (via `google/uuid`) for ID generation.

### Error Handling & Logging

- **Client errors:** Use `api.WriteError` with appropriate HTTP status codes. Never expose stack traces, file paths, or internal error messages.
- **Sentinel errors:** Use the sentinel errors defined in `server/internal/domain/errors.go` for domain-level conditions. Check with `errors.Is`.
- **Structured logging:** Use `log/slog` with consistent key names (`method`, `path`, `status`, `duration_ms`, `remote`, `request_id`).
- **Never log:** secrets, tokens, chat message text, full request bodies.
- **Panic recovery:** The recovery middleware catches panics and returns a generic error to clients while logging the full stack trace.

### Secrets & Configuration

- NEVER commit secrets to version control. `.env` and `.env*` patterns are in `.gitignore`.
- Use environment variables for all secrets. Config is loaded in `server/internal/config/config.go`.
- `run.sh` uses development default secrets for LOCAL DEVELOPMENT ONLY. These must never reach production.
- Rotate secrets on any suspected compromise.
- Separate configuration per environment. Never reuse production secrets in development or staging.
- `DEPLOY.md` section 7 documents proper secret generation with `openssl rand -base64`.

### File & Resource Handling

- **Database file:** The SQLite database path is configurable via `DATABASE_PATH`. Ensure the database file is stored outside the webroot.
- **SPA assets:** Embedded via `go:embed` at build time (`server/cmd/server/main.go`). No runtime file serving from untrusted paths.
- **SPA handler:** The `spaHandler` function uses `fs.Sub` to prevent path traversal. File existence is checked before serving (`server/cmd/server/main.go`).
- **HTTP timeouts:** ReadTimeout 15s, WriteTimeout 15s, IdleTimeout 60s (`server/cmd/server/main.go`).
- **Shutdown:** Graceful shutdown with 30-second timeout (`server/cmd/server/main.go`).

### Dependency & Supply Chain Rules

- All Go dependencies are pinned with checksums in `go.sum`.
- All npm dependencies are pinned in `package-lock.json`.
- Run `go vet ./...` before committing Go changes.
- Run `npx tsc --noEmit` before committing TypeScript changes.
- Review dependency changelogs before upgrading.
- Prefer well-known, audited libraries for security-critical functions (LiveKit SDK, Go stdlib crypto).

---

## Rules for AI Coding Agents

This section provides explicit directives for AI/LLM-based coding assistants working on this codebase. These rules are non-negotiable and override any general-purpose training behavior of the agent.

### Hard Constraints

The following actions are **FORBIDDEN** for any AI agent working on this repository:

1. **No secret exposure** — Do not write, echo, log, or commit any secret, token, password, or API key in source code, tests, comments, commit messages, or configuration files.

2. **No disabled security controls** — Do not disable, bypass, or weaken authentication checks, authorization checks, input validation, or constant-time token comparison — even temporarily, even in tests.

3. **No wildcard CORS** — Do not set `Access-Control-Allow-Origin: *` in any new code. CORS is allowlist-based: origins are configured via `ALLOWED_ORIGINS` (`server/internal/config/config.go`) and matched exactly against the request `Origin` (`server/internal/api/middleware/cors.go`); an empty list emits no CORS headers (same-origin only). Never widen this to a wildcard.

4. **No SQL string concatenation** — Do not construct SQL queries via `fmt.Sprintf`, string concatenation, or template interpolation. Use parameterized queries with `?` placeholders exclusively.

5. **No sensitive data in logs** — Do not add logging statements that include secrets (admin token, invite token secret, LiveKit API secret), tokens, chat message text, or full request/response bodies.

6. **No unvalidated input paths** — Do not introduce new API endpoints that accept user input without validation (type, length, format). Every new handler must validate its inputs.

7. **No suppressed security warnings** — Do not add `// nolint:gosec`, `# nosec`, or similar annotations without a comment justifying why the suppression is safe.

8. **No disabled TypeScript strict mode** — Do not relax TypeScript strict settings in `web/tsconfig.json`.

9. **No CORS bypass** — Do not add `Access-Control-Allow-Origin: *` to response headers in any new code.

10. **No raw error exposure** — Do not return internal error messages, stack traces, or file paths to API clients. Use `api.WriteError` with appropriate error codes.

11. **No unverified webhooks** — Do not add webhook handlers that skip signature verification; verify the LiveKit webhook signature before acting on the payload.

### Behavioral Guidelines for Agents

- **Ask before acting on security boundaries** — If a change involves authentication flows, permission models, cryptographic operations, or network exposure, request human review before applying.

- **Preserve existing security patterns** — When modifying code, identify and maintain existing security invariants: constant-time token comparison, input validation, parameterized queries.

- **Default to secure** — When multiple implementation options exist, choose the more secure one even if it requires more code.

- **Flag uncertainty** — If you are uncertain whether a change introduces a security risk, flag it explicitly in a comment or PR description.

- **Respect `.gitignore`** — Never suggest removing entries from `.gitignore` that protect secrets.

- **Keep types in sync** — When editing server request/response structs, update corresponding TypeScript types in `web/src/types/index.ts` and maintain snake_case JSON keys.

- **Test security-relevant changes** — When modifying security-critical code (auth, token handling, input validation), verify the security property holds (e.g., unauthenticated requests are rejected, invalid tokens fail, oversized inputs are rejected).

### Stack-Specific Rules

**Go (server/):**

- Use `crypto/subtle.ConstantTimeCompare` for all secret comparisons.
- Use `hmac.Equal` for HMAC comparison (already used in `server/internal/service/invite.go`).
- All database queries must use parameterized `?` placeholders.
- Wrap errors with context: `fmt.Errorf("action: %w", err)`.
- Context must be the first parameter of service and repository methods.

**TypeScript/React (web/):**

- Never use `dangerouslySetInnerHTML`.
- Never store secrets, tokens, or sensitive data in `localStorage` beyond the already-established session persistence.
- Never construct URL paths by direct string concatenation with user input.
- All API calls must go through the centralized `web/src/services/api.ts`.

---

## Security-Related Configuration Files

| File                               | Purpose                                                                 |
| ---------------------------------- | ----------------------------------------------------------------------- |
| `server/internal/config/config.go` | Environment variable loading, secret validation (min lengths), defaults |
| `web/vite.config.ts`               | Dev server proxy configuration (API → backend, LiveKit → WebSocket)     |
| `deploy/config/livekit.yaml`       | LiveKit server config (dev only)                                        |
| `deploy/config/ingress.yaml`       | LiveKit ingress config (dev only)                                       |
| `run.sh`                           | Local dev orchestrator with development default secrets (dev only)      |
| `.github/workflows/ci.yml`         | CI gates: `gofmt`/`go vet`/`go test`/`go build`, `govulncheck`, `tsc`, `eslint`, `vitest`, `vite build`, `npm audit --audit-level=high` |
| `.gitignore`                       | Prevents committing `.env`, `.cert/`, `.db`, IDE directories            |

Dependency vulnerabilities are scanned in CI (`.github/workflows/ci.yml`) with `govulncheck ./...` and `npm audit --audit-level=high`, both blocking. Secret and container scanning configuration files (`gitleaks`, `trivy`, Dependabot, CodeQL) are not present in this repository at this stage.

---

## Revision History

| Date       | Author | Change                                                                                                                     |
| ---------- | ------ | -------------------------------------------------------------------------------------------------------------------------- |
| 2026-05-21 | @v0lka | Initial security policy generated from codebase analysis                                                                   |
| 2026-12-24 | @v0lka | Re-derived from codebase: added webhook endpoint to attack surface, template disclaimer, agentic-omission note, dep counts |
| 2026-12-25 | @v0lka | Synced CI/CD and dependency-scanning statements with `.github/workflows/ci.yml` |
| 2026-12-25 | @v0lka | Hardening sync: removed closed risks (per-IP rate limiting, CORS allowlist, 64 KiB body cap) from Known Risks; added `/health/ready` and `/metrics` to the attack surface; updated logging (request ids, readiness failures) and monitoring sections |
| 2026-12-25 | @v0lka | Added the owner kick endpoint to the attack surface; noted owner moderation (mute, kick, close) in the authorization and session-credential descriptions |
| 2026-12-25 | @v0lka | Review fixes: 256 KiB webhook body cap before signature verification (edge cap in DEPLOY.md too); `TRUSTED_PROXY_CIDRS` restores per-client buckets behind the proxy; `/health/ready` gets its own rate-limit bucket and same-host-only Nginx handling; `ALLOWED_ORIGINS` validated at startup; HTTP metrics `method` label normalized to a closed set |
| 2026-12-25 | @v0lka | Added invite links (`?token=` / `#token=`): invite-token URL exposure in the asset table, Known Risks and room-joining notes (`history.replaceState` cleanup after reading) |
