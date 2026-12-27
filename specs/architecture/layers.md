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
internal/service            rooms, invitations, delegation, streams, chat and cinema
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
| Transport | `server/internal/api/handlers`, `server/internal/api/middleware` | HTTP I/O, input validation, HTTP status/error-code mapping | `internal/api`, `internal/config`, `internal/domain`, `internal/service`, UUID validation |
| Transport helpers | `server/internal/api` | `DecodeJSON` (rejects unknown fields), `WriteJSON`, `WriteError`, `FormatTime` | stdlib |
| Service | `server/internal/service` | Room lifecycle, invitations, stream authority and retirement, chat and cinema commands | `internal/domain`, `internal/repository`, `internal/livekit`, UUID generation |
| External adapter | `server/internal/livekit` | LiveKit token issuance, WHIP ingress create/delete, room service mute/metadata | LiveKit SDKs, Twirp errors |
| Observability | `server/internal/metrics` | Prometheus metrics: HTTP request counter + latency histogram middleware, `/metrics` exposition handler, webhook and cleanup counters, active-entity gauges (`StatsSource`) | `prometheus/client_golang`, stdlib |
| Persistence contract | `server/internal/repository` | `RoomRepository`, `ParticipantRepository`, `StreamRepository`, `MessageRepository`, `CinemaRepository` | `internal/domain` |
| Persistence impl | `server/internal/repository/sqlite` | SQL queries, migrations runner, cleanup runner | `internal/domain`, `internal/repository`, `database/sql`, `modernc.org/sqlite` |
| Domain | `server/internal/domain` | `Room`, `ParticipantSession`, `StreamSession`, `CinemaSession`, `ChatMessage`, chat commands and views, sentinel errors | stdlib only |
| Config | `server/internal/config` | Environment variable parsing and validation | stdlib |

`RoomService` defines `LiveKitRoomService` and `StreamEnder`. `StreamService` implements `StreamEnder` and uses the room, participant and stream repositories plus `IngressManager`. The LiveKit adapter implements `CreateWHIPIngress`, `DeleteIngress` and `RetireRoomIngress`. The last operation reconciles a claim when the server lacks an Ingress ID.

The LiveKit webhook (`livekitWebhook` in `server/cmd/server/main.go`) sits in the entry layer and depends on one narrow interface, `streamTerminator` (`EndActiveStreamByIngress`), satisfied by `*service.StreamService`; it receives no repository instances, so the `ingress_ended` path reaches persistence only through the service layer for both remote retirement and local cleanup.

## Web Layers (React + TypeScript)

```
components/        presentational React components (VideoPanel, ChatPanel, Participants, ...)
    │
    ├──► hooks/    useLiveKitRoom, useSessionRestore, useDelegation, useCinema, useChat, useVoiceChat
    │       │
    │       ├──► stores/   room, stream, chat, participant, preferences and listening state
    │       ├──► services/ api.ts (all REST calls)
    │       └──► livekit-client SDK
    │
    ├──► stores/   Zustand stores
    └──► types/    shared API/wire types and client types (snake_case JSON shapes, LiveKitParams)
```

| Layer | Directory | Responsibility | May import |
| --- | --- | --- | --- |
| Components | `web/src/components` | Rendering, local UI state, connection statistics and transient film reactions | hooks, stores, services, types, utils, `livekit-client`, UI libraries |
| Hooks | `web/src/hooks` | LiveKit wiring, recovery, chat sync, delegation, cinema, polling, audio and shortcuts | stores, services, types, utils, `livekit-client` |
| Services | `web/src/services/api.ts` | All Control API REST calls (`/api/v1/...`) | `fetch`, `types` |
| Media services | `web/src/services/speech.ts`, `web/src/services/output.ts` | Local speech queue, listener consent and media output routing | browser APIs, stores, utilities |
| Stores | `web/src/stores` | Shared client state (Zustand) | `types`, other stores (e.g. `streamStore` uses storage helpers from `roomStore`) |
| Types | `web/src/types/index.ts` | Wire types matching Go JSON tags plus shared client-only types (`LiveKitParams`) | — |
| Utils | `web/src/utils` | Logging, notification sounds, invite links, diagnostics, broadcast and text helpers | listening and preference stores for sound cues |
| App | `web/src/App.tsx` | Composition root: wires hooks and components, holds LiveKit params and audio processing state, renders `LandingScreen` or the room layout | all of the above |

## Invariants

- HTTP handlers depend on the service layer and never query SQLite directly; services depend on repository interfaces, never on `internal/repository/sqlite` concrete types — `TestHandlersDoNotImportSQLite`, `TestServicesDoNotImportSQLiteOrHTTP`, `TestRepositoryInterfacesDoNotImportSQL`, `TestOnlySQLitePackageImportsDriver` (architecture suite).
- `internal/domain` imports only the Go standard library — `TestDomainImportsStdlibOnly` (architecture suite).
- `internal/api` and `internal/config` import stdlib only — `TestTransportHelpersAreStdlibOnly`, `TestConfigIsStdlibOnly` (architecture suite).
- `internal/livekit` uses the LiveKit SDKs and typed Twirp errors and stays independent of service, API and repository packages — `TestLiveKitAdapterDoesNotImportOuterLayers` (architecture suite).
- `internal/metrics` depends on `prometheus/client_golang` and the standard library, never on service/api/repository or SQL; it consumes active-entity counts through its own `StatsSource` interface, adapted from the repositories in the composition root — `TestMetricsDoesNotImportOuterLayers` (architecture suite). Only `server/cmd/server/main.go` imports `internal/metrics`: the HTTP metrics come from `metrics.HTTPMiddleware` wrapped around the whole middleware chain, and the webhook/cleanup/gauge increments happen in the entry layer — `TestMetricsIsImportedOnlyByEntryLayer` (architecture suite).
- Services validate commands and coordinate external calls. SQLite checks membership, capacity, version and slot conditions inside the relevant transactions so concurrent changes cannot bypass them. See [persistence](../contracts/persistence.md).
- `StreamService.EndActiveStream` retires the Ingress before ending the row and conditionally releasing the slot. This includes `ingress_ended` because a WHIP key can outlive a publication. LiveKit success or typed NotFound confirms retirement. On failure retain the slot, record `stopping` and retry. Detached bounded calls survive caller cancellation.
- Errors cross from lower to upper layers wrapped with `fmt.Errorf("...: %w", err)` and are matched with `errors.Is` against sentinels in `server/internal/domain/errors.go`.
- Time values cross the persistence boundary as UTC RFC 3339 strings; API responses format time with `api.FormatTime` — `TestFormatTimeIsUTCRFC3339` (api suite).
- Every REST call from the frontend goes through `web/src/services/api.ts` — `TestWebRestCallsGoThroughAPIService` (architecture suite).
- JSON field names on the wire are `snake_case` and stay identical in Go struct tags and `web/src/types/index.ts` — `TestWireTypesMatchTS` (handlers suite).

## Anti-Patterns

- **SQL in a handler** — bypasses repository interfaces and makes the service untestable; put queries in `internal/repository/sqlite` (caught by `TestHandlersDoNotImportSQLite`).
- **Handler importing `sqlite`** — breaks the persistence boundary; wire repositories in `server/cmd/server/main.go` only (caught by `TestHandlersDoNotImportSQLite`).
- **Passing repositories into the webhook handler** — keep Ingress retirement and persistence in the service layer behind `EndActiveStreamByIngress`.
- **Importing `internal/metrics` below the entry layer** — services, handlers and repositories never touch Prometheus; metric increments for webhook and cleanup events happen in the composition root, and HTTP metrics come from `metrics.HTTPMiddleware` in the chain (caught by `TestMetricsIsImportedOnlyByEntryLayer`).
- **`domain` importing `service` or SDKs** — inverts the dependency direction and creates import cycles (caught by `TestDomainImportsStdlibOnly`).
- **Calling `fetch` from a component** — fragments error handling and API shape; add a function to `web/src/services/api.ts` (caught by `TestWebRestCallsGoThroughAPIService`).
- **Trusting frontend role checks** — server authorization includes the current assignment, room, membership and slot.
- **Returning raw errors to clients** — handlers map sentinel errors to `{error:{code,message}}` and log internal errors via `slog`; never leak implementation details.
