# AGENTS.md

Guide for autonomous coding agents working in this repository.

## Repo Overview

- `server/` — Go control API (`net/http` ServeMux, SQLite via `modernc.org/sqlite`, LiveKit SDKs, embedded SPA). Requires **Go 1.26.12 or newer** (`server/go.mod` declares `go 1.26.12`).
- `web/` — React 18 + TypeScript + Vite 6 + Tailwind 3 SPA (`zustand` stores, `livekit-client`).
- `deploy/config/` — local dev configs: `livekit.yaml`, `ingress.yaml`.
- `specs/` — specification tree (architecture, domain, contract, ADR documents). Start at `specs/INDEX.md`.
- UI/UX history — stages 0–6 of the UI/UX roadmap are implemented and the 26 Dec 2026 stabilization pass fixed all 10 review findings; open acceptance items are Windows TTS, a physical Bluetooth headset, a screen reader, 200% zoom and joint sessions with people. The browser-probe setup and results are described inline in [README](README.md#server).
- `SECURITY.md` — security policy (must be read before changes).
- `DEPLOY.md` — production server deployment guide.
- `README.md` — product overview, quick start, API reference.
- `run.sh` — local dev orchestrator (Redis + LiveKit + Ingress + server + web).

## Cursor / Copilot Rules

- No `.cursor/rules/`, `.cursorrules`, or `.github/copilot-instructions.md` exist in this repo.

## Specifications

Detailed system specs live in `specs/`. Before making structural changes, read the relevant spec:

- Start with `specs/INDEX.md` to find the right document for your task (it has a Task → Spec map).
- `specs/META.md` defines spec formats, templates and update rules.
- Spec integrity is enforced by tests in `server/internal/specdoc` (`TestIndexSync`, `TestCrossRefIntegrity`, `TestKeyFilePathsExist`, `TestTemplateConformance`):
  - every `.md` file under `specs/` must be listed in `specs/INDEX.md` and vice versa;
  - cross-references must resolve;
  - paths listed under `## Key Files` must exist from the repo root;
  - each document must contain the sections from the `META.md` template, in template order.

## Build, Lint, Test Commands

### Top-level (local dev)

First prepare the [embedded SPA](README.md#local-development). The script builds Go before starting Vite and may stop existing processes on its ports. Use a disposable local database when testing upgrades. See [migration precautions](DEPLOY.md#chat-upgrade-and-smoke-test) before opening an older database.

- Start everything: `./run.sh` with the control API certificates, or `USE_HTTPS=false ./run.sh` for local HTTP
- Infra only: `./run.sh --infra`
- Server only: `./run.sh --server`
- Frontend only: `./run.sh --frontend`

### Server (Go)

Run from `server/`:

- Build: `go build ./cmd/server/`
- Lint (basic): `go vet ./...`
- Test (all): `go test ./...`
- Check concurrent paths: `go test -race -count=1 ./...`
- Test (single package): `go test ./internal/service`
- Test (single test name): `go test ./internal/service -run TestName`
- Test (single test name, all packages): `go test ./... -run TestName`

Notes:

- `server/cmd/server/migrations/` holds the SQL migrations embedded by `server/cmd/server/main.go`.
- The server embeds the built SPA at `server/cmd/server/dist/` (`//go:embed all:dist`). That directory is git-ignored, and `go build` fails with `pattern all:dist: no matching files found` when it is missing or empty. For a full production build, build the web app and copy `web/dist/` to `server/cmd/server/dist/`.
- `go test ./...` includes the guard suites — see [Verification / Guard Tests](#verification--guard-tests). Run the full suite, not just the package you touched: layering, wire-contract and spec tests live in other packages.

### Web (React + Vite)

Run from `web/`:

- Install from the lockfile: `npm ci`
- Dev server: `npm run dev`
- Build (typecheck + build): `npm run build` (runs `tsc && vite build`)
- Preview prod build: `npm run preview`
- Typecheck only: `npx tsc --noEmit`
- Lint: `npm run lint` (`eslint src`, flat config in `web/eslint.config.js`)
- Tests: `npm test` (`vitest run`, jsdom + `@testing-library/react`, config in `web/vitest.config.ts`)

Notes:

- Vite 6 requires Node `^18.0.0 || ^20.0.0 || >=22.0.0`; the lint/test tooling (eslint 10, vitest 5, jsdom 31) requires Node `^22.22.2 || ^24.15.0 || >=26` (the intersection of their `engines`; `web/package.json` declares it under `engines`); CI runs Node 24, `DEPLOY.md` installs Node 22 LTS.
- The Vite dev server only enables HTTPS when `web/.cert/cert.pem` and `web/.cert/key.pem` exist; otherwise it falls back to HTTP with a warning.

## Code Style Guidelines

### Go (server/)

- Formatting: run `gofmt` (Go standard formatting). Use tabs, not spaces.
- Imports: group stdlib, third-party, and local imports with blank lines (goimports style).
- Naming:
  - Packages: short, lowercase, no underscores.
  - Types/structs: `PascalCase`.
  - Vars/fields: `camelCase` (exported `PascalCase`).
  - Errors: exported sentinel errors in `internal/domain/errors.go` (`ErrRoomNotFound`, `ErrNotOwner`, `ErrStreamSlotOccupied`, …).
- Error handling:
  - Wrap errors with context using `fmt.Errorf("action: %w", err)`.
  - Prefer sentinel errors for domain conditions and check with `errors.Is`.
  - Return early on error; avoid deep nesting.
- Context:
  - Service methods accept `context.Context` as first arg and pass it to repositories.
  - Use `r.Context()` in HTTP handlers.
- API layer:
  - Use `api.DecodeJSON` (rejects unknown fields) + `api.WriteJSON`/`api.WriteError` for request/response.
  - Error envelope is `{"error":{"code","message"}}`; map sentinel errors to the codes catalogued in `specs/contracts/http-api.md`.
  - Validate inputs and return appropriate HTTP status + code/message.
  - Prefer constant-time compare for secrets (`crypto/subtle`).
- JSON:
  - Struct tags use snake_case (e.g., `room_id`).
  - Timestamps formatted with RFC3339 in UTC via `api.FormatTime`.
- Logging:
  - Use structured logging with `log/slog` (`slog.NewJSONHandler` in `main.go`); keep keys stable.
  - Middleware chain order is `Metrics -> RequestID -> Recovery -> Logger -> CORS -> RateLimit -> mux` (`internal/api/middleware` + `internal/metrics`).
- Layering (enforced by `internal/architecture` tests — see below):
  - `internal/domain`, `internal/api`, `internal/config` import the standard library only.
  - `internal/api/handlers` must not import `database/sql`, `modernc.org/sqlite` or `internal/repository/sqlite`.
  - `internal/service` must not import `database/sql`, `modernc.org/sqlite`, `internal/repository/sqlite`, `net/http` or `internal/api`.
  - Only `internal/repository/sqlite` may import `database/sql` / `modernc.org/sqlite`.
  - `internal/livekit` must not import `internal/service`, `internal/api`, `internal/api/handlers`, `internal/repository`, `internal/repository/sqlite`.
  - Only `cmd/server` may import `internal/metrics` from outside that package. Keep metrics independent of the service, API, repository and SQL layers.
  - Wire concrete repositories/services in `server/cmd/server/main.go` only.

### TypeScript/React (web/)

- Formatting:
  - Use single quotes (`'`), no semicolons.
  - 2-space indentation (default Vite/TS style in this repo).
- Types:
  - Shared wire types live in `web/src/types/index.ts` and mirror Go JSON tags — pinned by `TestWireTypesMatchTS` (handlers suite).
  - Use `interface` for object shapes, `type` for unions.
  - JSON payloads use snake_case keys to match server responses.
- React:
  - Use functional components and hooks.
  - State is managed with Zustand stores in `web/src/stores/`.
- API client:
  - Centralize API calls in `web/src/services/api.ts`. Calling `fetch(` from any other file under `web/src` fails `TestWebRestCallsGoThroughAPIService`.
  - Throw on non-OK responses with a descriptive message.
- Imports:
  - Prefer type-only imports with `import type`.
  - Group external imports first, then local.
- Tailwind:
  - Tailwind is configured in `web/tailwind.config.js`.
  - Keep class lists readable; extract complex UI into components.

## Project Structure Conventions

### Server layering

- `cmd/server/main.go`: composition root — config, DB, migrations, LiveKit wiring, routes, SPA embed, LiveKit webhook, startup recovery, pending broadcast stops, closed-room reconciliation and retention cleanup.
- `cmd/server/migrations/`: embedded SQL migrations (`001_initial_schema.sql`, `002_drop_source_columns.sql`, `003_add_muted_by_owner.sql`, `004_add_kicked.sql`, `005_room_details.sql`, `006_cinema.sql`, `007_chat.sql`, `008_delegation.sql`, `009_chat_sequence.sql`). Register each embedded migration in `cmd/server/main.go`. Migration 007 closes legacy rooms and revokes their sessions.
- `internal/api/handlers`: HTTP handlers (validation, status mapping, JSON I/O).
- `internal/api/middleware`: request IDs, recovery, logging, CORS and rate limiting.
- `internal/metrics`: Prometheus instrumentation and the outer HTTP middleware.
- `internal/api`: transport helpers — `DecodeJSON`, `WriteJSON`, `WriteError`, `FormatTime`.
- `internal/service`: room and invite lifecycle, OBS delegation and teardown, Cinema sessions and polls, chat commands and persistence.
- `internal/livekit`: LiveKit adapters (tokens, ingress, room service).
- `internal/repository`: persistence interfaces (`interfaces.go`).
- `internal/repository/sqlite`: SQLite implementations, migration runner, cleanup runner.
- `internal/domain`: core domain models and sentinel errors (stdlib only).
- `internal/config`: environment parsing, validation and single or multiple room creation keys (`admin.go`).
- `internal/architecture`, `internal/specdoc`: test-only guard packages (no production code).

### Web layering

- `src/components`: UI components
- `src/hooks`: session actions and recovery, LiveKit and voice, device selection, chat sync, Cinema, broadcast delegation, polling and shortcuts
- `src/stores`: room, stream, chat, participants, listening state and device preferences
- `src/services`: REST client (`api.ts`), local speech (`speech.ts`) and audio output (`output.ts`)
- `src/types`: shared type definitions (`index.ts`)
- `src/utils`: logging, notifications, invite links, chat text, broadcast helpers and diagnostics

## Verification / Guard Tests

`go test ./...` from `server/` runs these guard suites. They fail fast on structural drift, so fix the code (or the spec) rather than the test:

| Package | Enforces |
| --- | --- |
| `cmd/server` | `TestChatUpgradeAndAccess`, `TestCinemaAPI`, `TestDelegationUpgrade`, `TestDelegation`, `TestInterruptedBroadcast` |
| `internal/architecture` | layer import rules listed above, plus `TestWebRestCallsGoThroughAPIService` (only `web/src/services/api.ts` may call `fetch(`) |
| `internal/specdoc` | `specs/` structure: INDEX sync, cross-references, Key Files paths, template sections |
| `internal/api/handlers` | `TestWireTypesMatchTS` (Go JSON tags ↔ `web/src/types/index.ts`), `TestTSWireTypesPresent` |
| `internal/api` | `TestDecodeJSONRejectsUnknownFields`, `TestWriteErrorEnvelope`, `TestFormatTimeIsUTCRFC3339` |
| `internal/api/middleware` | `TestCORSPreflightShortCircuits`, `TestRecoveryReturnsJSONErrorEnvelope`, `TestCORSHeaders` |
| `internal/config` | `TestAdminKeySets`, `TestLoadDefaults`, `TestLoadRejectsShortInviteSecret`, `TestLoadRejectsShortAdminToken`, `TestLoadRejectsInvalidRoomDefaultTTL`, `TestTLSEnabledRequiresBothPaths`, `TestConfigConstants` |
| `internal/repository/sqlite` | `TestSchemaMatchesContract`, `TestSchemaIndexes`, `TestMigrationsRecorded`, `TestMigrationsAreIdempotent`, `TestChatMessageUniquePerRoom` |
| `internal/service` | room, invite, stream, Cinema and chat rules, including owner checks, moderation, slot exclusivity and limits |

## Security Policy

This project maintains a security policy in [SECURITY.md](./SECURITY.md).
All AI coding agents MUST read and follow SECURITY.md before making changes.
It contains:

- Threat model and trust boundaries
- Attack surface documentation for all API endpoints
- Secure coding guidelines specific to Go + React/TypeScript stack
- Hard constraints and forbidden patterns for AI agents
- Vulnerability reporting procedures
- Known risks and accepted trade-offs

Any code contribution that violates the rules in SECURITY.md will be rejected.

## Working Safely

- Do not commit secrets (env files, tokens, `.cert/`).
- Keep private session IDs in request bodies. LiveKit identities, moderation targets, delegation offers, chat authors and mentions use public IDs. A delegate controls OBS only. Room management stays with the owner.
- A pending explicit exit retries only `/leave`. Preserve that intent across reloads. Ordinary recovery restores saved OBS credentials only for the confirmed broadcaster and matching slot.
- When editing server responses or request bodies, update types in `web/src/types/index.ts`, `web/src/services/api.ts`, and `specs/contracts/http-api.md`; `TestWireTypesMatchTS` fails until Go and TS agree.
- Keep API field names in sync between Go JSON tags and TS types (snake_case on the wire).
- Keep `specs/` and `README.md`/`DEPLOY.md` in sync with code: adding a spec file requires listing it in `specs/INDEX.md`; changing an embedded-assets path, env var default or port requires updating the specs and deployment docs.
- Never commit `server/cmd/server/dist/` (git-ignored) or `web/dist/`.
- Follow the security policy in [SECURITY.md](./SECURITY.md).

## Useful References

- Local dev: `./run.sh` (or selective flags)
- Server main entry: `server/cmd/server/main.go`
- REST handlers: `server/internal/api/handlers/`
- Middleware: `server/internal/api/middleware/`
- Configuration: `server/internal/config/config.go` and `server/internal/config/admin.go`
- Migrations: `server/cmd/server/migrations/`
- Frontend entry: `web/src/main.tsx`
- Specs index: `specs/INDEX.md`
- Production deployment: `DEPLOY.md`
- Product/API overview: `README.md`
