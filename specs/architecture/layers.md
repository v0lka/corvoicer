# Layered Architecture

## Context

Corvoicer is two applications in one repository: a Go Control API (`server/`) and a React SPA (`web/`). Each has a fixed layering. Because the code is small, the layering is easy to violate accidentally (a handler touching SQL, a service importing HTTP). These rules keep business rules in services and keep persistence and transport details at the edges.

## Server Layers (Go)

```
cmd/server/main.go          composition root: config, DB, migrations, wiring, routes, SPA embed
        │
        ├──────────────────────────────► internal/metrics (Prometheus: HTTP middleware, /metrics, webhook/cleanup counters, active-entity gauges)
        ▼
internal/api/handlers       HTTP decode/validate, status mapping, JSON responses
internal/api/middleware     request-id -> recovery -> logger -> CORS -> rate-limit
internal/api                DecodeJSON, WriteJSON, WriteError, FormatTime
        │
        ▼
internal/service            business rules and orchestration (room, stream, message, invite)
        │
        ├──────────────────────────────► internal/livekit (LiveKit SDK adapters: tokens, ingress, room service)
        ▼
internal/repository         repository interfaces (persistence boundary)
internal/repository/sqlite  SQLite implementations, migrations, cleanup runner
        │
        ▼
internal/domain             entities and sentinel errors, stdlib only
```

| Layer | Package / directory | Responsibility | May import |
| --- | --- | --- | --- |
| Entry | `server/cmd/server/main.go` | Build the dependency graph, register routes, start HTTP server, SPA embed, cleanup loop | all internal packages |
| Transport | `server/internal/api/handlers`, `server/internal/api/middleware` | HTTP I/O, input validation, HTTP status/error-code mapping | `internal/api`, `internal/domain`, `internal/service` |
| Transport helpers | `server/internal/api` | `DecodeJSON` (rejects unknown fields), `WriteJSON`, `WriteError`, `FormatTime` | stdlib |
| Service | `server/internal/service` | Business rules: room lifecycle, stream slot, chat limits, invite signing | `internal/domain`, `internal/repository`, `internal/livekit` |
| External adapter | `server/internal/livekit` | LiveKit token issuance, WHIP ingress create/delete, room service mute/metadata | LiveKit SDKs, `internal/domain` |
| Observability | `server/internal/metrics` | Prometheus metrics: HTTP request counter + latency histogram middleware, `/metrics` exposition handler, webhook and cleanup counters, active-entity gauges (`StatsSource`) | `prometheus/client_golang`, stdlib |
| Persistence contract | `server/internal/repository` | `RoomRepository`, `ParticipantRepository`, `StreamRepository`, `MessageRepository` interfaces | `internal/domain` |
| Persistence impl | `server/internal/repository/sqlite` | SQL queries, migrations runner, cleanup runner | `internal/domain`, `database/sql` |
| Domain | `server/internal/domain` | `Room`, `ParticipantSession`, `StreamSession`, `ChatMessage`, sentinel errors | stdlib only |
| Config | `server/internal/config` | Environment variable parsing and validation | stdlib |

`RoomService` depends on narrow interfaces it defines itself (`LiveKitRoomService`, `StreamEnder`) and `StreamService` depends on `IngressManager` (`CreateWHIPIngress`, `DeleteIngress`) plus the repository interfaces it composes (`RoomRepository`, `ParticipantRepository` for the post-insert broadcaster re-check, `StreamRepository`), so the service layer stays mockable; `*StreamService` satisfies `StreamEnder` and `*livekit.IngressService` satisfies `IngressManager`.

The LiveKit webhook (`livekitWebhook` in `server/cmd/server/main.go`) sits in the entry layer and depends on one narrow interface, `streamTerminator` (`EndActiveStreamByIngress`), satisfied by `*service.StreamService`; it receives no repository instances, so the `ingress_ended` path reaches persistence only through the service layer and issues no outbound LiveKit call (the ingress already ended).

## Web Layers (React + TypeScript)

```
components/        presentational React components (VideoPanel, ChatPanel, Participants, ...)
    │
    ├──► hooks/    useLiveKitRoom, useChat, useVoiceChat, useAudioDevices
    │       │
    │       ├──► stores/   Zustand state containers (room, stream, chat, participant)
    │       ├──► services/ api.ts (all REST calls)
    │       └──► livekit-client SDK
    │
    ├──► stores/   Zustand stores
    └──► types/    shared API/wire types and client types (snake_case JSON shapes, LiveKitParams)
```

| Layer | Directory | Responsibility | May import |
| --- | --- | --- | --- |
| Components | `web/src/components` | Rendering and local UI state; no direct `fetch` | `hooks`, `stores`, `services`, `types`, `utils`, type-only `livekit-client`, UI libraries |
| Hooks | `web/src/hooks` | LiveKit room wiring, session restore and session/stream/chat actions, mic control, device enumeration | `stores`, `services`, `types`, `utils`, `livekit-client` |
| Services | `web/src/services/api.ts` | All Control API REST calls (`/api/v1/...`) | `fetch`, `types` |
| Stores | `web/src/stores` | Shared client state (Zustand) | `types`, other stores (e.g. `streamStore` uses storage helpers from `roomStore`) |
| Types | `web/src/types/index.ts` | Wire types matching Go JSON tags plus shared client-only types (`LiveKitParams`) | — |
| Utils | `web/src/utils` | Logging, notification sounds | — |
| App | `web/src/App.tsx` | Composition root: wires hooks and components, holds LiveKit params and audio processing state, renders `LandingScreen` or the room layout | all of the above |

## Invariants

- HTTP handlers depend on the service layer and never query SQLite directly; services depend on repository interfaces, never on `internal/repository/sqlite` concrete types — `TestHandlersDoNotImportSQLite`, `TestServicesDoNotImportSQLiteOrHTTP`, `TestRepositoryInterfacesDoNotImportSQL`, `TestOnlySQLitePackageImportsDriver` (architecture suite).
- `internal/domain` imports only the Go standard library — `TestDomainImportsStdlibOnly` (architecture suite).
- `internal/api` and `internal/config` import stdlib only — `TestTransportHelpersAreStdlibOnly`, `TestConfigIsStdlibOnly` (architecture suite).
- `internal/livekit` depends on LiveKit SDKs and `internal/domain`, not on service/api/repository — `TestLiveKitAdapterDoesNotImportOuterLayers` (architecture suite).
- `internal/metrics` depends on `prometheus/client_golang` and the standard library, never on service/api/repository or SQL; it consumes active-entity counts through its own `StatsSource` interface, adapted from the repositories in the composition root — `TestMetricsDoesNotImportOuterLayers` (architecture suite). Only `server/cmd/server/main.go` imports `internal/metrics`: the HTTP metrics come from `metrics.HTTPMiddleware` wrapped around the whole middleware chain, and the webhook/cleanup/gauge increments happen in the entry layer — `TestMetricsIsImportedOnlyByEntryLayer` (architecture suite).
- Business rules (limits, slot exclusivity, role checks, token signing) live in `internal/service`, not in handlers or repositories.
- Stream termination is a single service sequence (`StreamService.endStream`: delete ingress -> end session -> clear active-stream slot); `StopStream` and `RoomService.LeaveRoom` (through `StreamEnder`) run it, while the webhook (through `EndActiveStreamByIngress`) skips the outbound `DeleteIngress` because the ingress already ended. The persistence steps run on a detached bounded context and the slot is released even when `streams.End` fails — enforced by `TestEndActiveStreamRunsDeleteEndClearInOrder`, `TestEndActiveStreamReleasesSlotEvenWhenEndFails`, `TestEndActiveStreamPersistenceSurvivesCancelledCallerContext`, `TestStopStreamRunsDeleteEndClearInOrder` and `TestLeaveByBroadcasterDelegatesToStreamEnder` (service suite).
- Errors cross from lower to upper layers wrapped with `fmt.Errorf("...: %w", err)` and are matched with `errors.Is` against sentinels in `server/internal/domain/errors.go`.
- Time values cross the persistence boundary as UTC RFC 3339 strings; API responses format time with `api.FormatTime` — `TestFormatTimeIsUTCRFC3339` (api suite).
- Every REST call from the frontend goes through `web/src/services/api.ts` — `TestWebRestCallsGoThroughAPIService` (architecture suite).
- JSON field names on the wire are `snake_case` and stay identical in Go struct tags and `web/src/types/index.ts` — `TestWireTypesMatchTS` (handlers suite).

## Anti-Patterns

- **SQL in a handler** — bypasses repository interfaces and makes the service untestable; put queries in `internal/repository/sqlite` (caught by `TestHandlersDoNotImportSQLite`).
- **Handler importing `sqlite`** — breaks the persistence boundary; wire repositories in `server/cmd/server/main.go` only (caught by `TestHandlersDoNotImportSQLite`).
- **Passing repositories into the webhook handler** — the webhook is an entry-layer callback; depend on `StreamService.EndActiveStreamByIngress` through an interface so termination stays in the service layer. The webhook performs no outbound LiveKit call: `ingress_ended` means the ingress is already gone, so only the persistence cleanup runs.
- **Importing `internal/metrics` below the entry layer** — services, handlers and repositories never touch Prometheus; metric increments for webhook and cleanup events happen in the composition root, and HTTP metrics come from `metrics.HTTPMiddleware` in the chain (caught by `TestMetricsIsImportedOnlyByEntryLayer`).
- **`domain` importing `service` or SDKs** — inverts the dependency direction and creates import cycles (caught by `TestDomainImportsStdlibOnly`).
- **Calling `fetch` from a component** — fragments error handling and API shape; add a function to `web/src/services/api.ts` (caught by `TestWebRestCallsGoThroughAPIService`).
- **Duplicating business checks in the frontend** — the UI may hide controls for UX, but the server remains the authority (e.g. owner-only stream start is enforced by `StreamService.StartStream`).
- **Returning raw errors to clients** — handlers map sentinel errors to `{error:{code,message}}` and log internal errors via `slog`; never leak implementation details.
