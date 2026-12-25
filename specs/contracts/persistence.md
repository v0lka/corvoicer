# Contract: Service Layer <-> SQLite Persistence

## Boundary Rule

The service layer depends on repository interfaces in `server/internal/repository` and passes `*domain` structs; SQL and the SQLite driver live only in `server/internal/repository/sqlite`. No other package imports `modernc.org/sqlite` or issues SQL — enforced by `TestOnlySQLitePackageImportsDriver` and `TestRepositoryInterfacesDoNotImportSQL` (architecture suite). All methods take `context.Context` first and store/return UTC timestamps as RFC 3339 text.

## Interfaces

| Interface | Package | Consumed By | Purpose |
| --- | --- | --- | --- |
| `RoomRepository` | `server/internal/repository/interfaces.go` | `RoomService`, `StreamService`, `CleanupRunner`, `main.statsSource` (gauges) | Rooms CRUD, atomic active-stream slot claim and conditional clear, status transition (`SetStatus`), participant count, expiry deletion (all statuses), closed-room listing for close reconciliation (`ListClosedNotExpired`), active-room count (`CountActive`) |
| `ParticipantRepository` | `server/internal/repository/interfaces.go` | `RoomService`, `MessageService`, `main.statsSource` (gauges) | Participant sessions, `left_at`, `muted_by_owner`, `kicked`, active listing (`ListActiveByRoom`, the room-close pass), atomic capacity-checked join insert (`CreateIfCapacity`), rejoin reactivation (`ClearLeftAtIfCapacity`, never reactivates kicked) and kick (`Kick`), global active count (`CountActive`) |
| `StreamRepository` | `server/internal/repository/interfaces.go` | `RoomService`, `StreamService`, `main.statsSource` (gauges) | Stream sessions, lookup by ID/ingress, state, end, active count (`CountActive`) |
| `MessageRepository` | `server/internal/repository/interfaces.go` | `MessageService`, `CleanupRunner` | Messages create/list/count/trim/expire |

Method signatures are defined by `server/internal/repository/interfaces.go` (the
compiler enforces them).

Every repository also exposes `CountActive(ctx) (int, error)` for the
active-entity gauges: rooms — `status='open' AND expires_at > now` (no longer
the exact inverse of `DeleteExpired`, which since room closing also reaps
expired closed rooms); participants — `left_at IS NULL`
across all rooms; streams — `ended_at IS NULL`, the same condition
`GetActiveByRoom`/`GetByIngressID` use (server-side stream states are only
`starting` and `stopped`, so `ended_at` is the source of "active"). The
metrics package consumes them through its own `metrics.StatsSource`
interface, adapted in `server/cmd/server/main.go`, so persistence stays
independent of observability — enforced by `TestRoomCountActive`,
`TestParticipantCountActive`, `TestStreamCountActive` (sqlite suite) and
`TestMetricsDoesNotImportOuterLayers` (architecture suite).

## Initialization

1. `sqlite.Open(cfg.DatabasePath)` — DSN `file:<path>?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate`, `SetMaxOpenConns(1)`, `SetMaxIdleConns(1)`, ping. Pragmas travel only through the driver's `_pragma=name(value)` parameter (`modernc.org/sqlite` ignores mattn-style `_journal_mode`/`_busy_timeout` keys), so each connection runs with WAL, `busy_timeout=5000`, `foreign_keys=1` and `synchronous=NORMAL` — enforced by `TestOpenAppliesPragmas` (sqlite suite). `_txlock=immediate` makes every `BeginTx` issue `BEGIN IMMEDIATE`, taking the write lock at transaction start.
2. `sqlite.RunMigrations(db, migrations)` — creates `schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT DEFAULT datetime('now'))`, applies each unapplied migration in a transaction, records its version. Statements are split on `;`-terminated lines; `--` comment lines and blanks are skipped. Re-running is a no-op — enforced by `TestMigrationsAreIdempotent` (sqlite suite).
3. Repositories are constructed: `NewRoomRepo`, `NewParticipantRepo`, `NewStreamRepo`, `NewMessageRepo`.
4. `CleanupRunner` starts a goroutine ticking every `5m` calling `RunOnce(ctx, retentionDays)`. `RunOnce` returns `CleanupStats{DeletedRooms, DeletedMessages, RoomErrors, MessageErrors}` — rows deleted per step plus one error increment per failed step (0 when the step succeeded); `Start` takes a reporter callback that receives each pass's stats (wired in `server/cmd/server/main.go` to the `corvoicer_cleanup_deleted_total`/`corvoicer_cleanup_errors_total` metrics; a nil reporter is allowed) — enforced by `TestRunOnceReturnsCleanupStats`, `TestRunOnceReportsFailedSteps`, `TestStartReportsStatsEachPass`, `TestStartAllowsNilReporter` (sqlite suite).

Embedded migrations (registered in `server/cmd/server/main.go`):

| Version | Name | Effect |
| --- | --- | --- |
| 1 | `initial_schema` | Creates `rooms`, `participant_sessions`, `stream_sessions`, `chat_messages`, indexes |
| 2 | `drop_source_columns` | Rebuilds `stream_sessions` without `source_kind`/`source_ref`/`include_system_audio` |
| 3 | `add_muted_by_owner` | Adds `participant_sessions.muted_by_owner INTEGER NOT NULL DEFAULT 0` |
| 4 | `add_kicked` | Adds `participant_sessions.kicked INTEGER NOT NULL DEFAULT 0` |

## Data Flow Across Boundary

### Schema (effective after all migrations)

The DDL lives in `server/cmd/server/migrations/`. The effective table/column set
is enforced by `TestSchemaMatchesContract`, the index set by `TestSchemaIndexes`,
and the applied migration versions by `TestMigrationsRecorded` (sqlite suite).

Tables: `rooms`, `participant_sessions`, `stream_sessions`, `chat_messages`,
`schema_migrations`. Key constraints: `UNIQUE(room_id, client_message_id)` on
`chat_messages`, `CHECK(status IN ('open','closed'))`,
`CHECK(role IN ('owner','member'))`, `ON DELETE CASCADE` from `rooms` (active
because `foreign_keys=1`, so deleting a room removes its participants, streams
and messages — enforced by `TestForeignKeysEnforced`, sqlite suite).

### Conversions

- `time.Time` <-> RFC 3339 text (`UTC().Format(time.RFC3339)` on write; `time.Parse(time.RFC3339, ...)` on read).
- Nullable columns via `sql.NullString` -> pointer fields (`*time.Time`, `*string`).
- `muted_by_owner` stored as INTEGER, exposed as `bool`, default `0` — enforced by `TestMutedByOwnerDefaultsToZero` (sqlite suite).
- `kicked` stored as INTEGER, exposed as `bool`, default `0` — enforced by `TestKickedDefaultsToZero` (sqlite suite). `Kick(id)` sets `left_at = now` and `kicked = 1` in one `UPDATE` statement; a normal leave (`SetLeftAt`) never sets `kicked` — enforced by `TestKickSetsKickedAndLeftAt` and `TestSetLeftAtDoesNotKick` (sqlite suite). `GetByID`/`ListActiveByRoom` scan the column.
- `ListByRoom` joins `participant_sessions` to populate `ChatMessage.DisplayName` (not stored on the message row) and returns newest-first; `before` uses the `created_at` of the cursor message.
- `End` sets `ended_at = now` and `state = 'stopped'`; active lookups use `ended_at IS NULL` (`GetByIngressID`, `GetActiveByRoom`). `GetByIngressID` backs `StreamService.EndActiveStreamByIngress`, the webhook's path into the termination sequence.
- The active stream slot is mutated only via `ClaimActiveStream` (`UPDATE rooms SET active_stream_session_id = ? WHERE room_id = ? AND active_stream_session_id IS NULL`) and `ClearActiveStream` (`UPDATE rooms SET active_stream_session_id = NULL WHERE room_id = ? AND active_stream_session_id = ?`); a zero row count on claim returns `domain.ErrStreamSlotOccupied` — enforced by `TestClaimActiveStreamIsExclusive` and `TestClearActiveStreamOnlyReleasesOwningStream` (sqlite suite).
- `CreateIfCapacity(p, maxActive)` runs one IMMEDIATE transaction: `SELECT COUNT(*) FROM participant_sessions WHERE room_id = ? AND left_at IS NULL`; `count >= maxActive` rolls back with `domain.ErrRoomFull` and inserts nothing; otherwise it inserts the row and commits. Active rows only (`left_at IS NULL`) count toward the cap; rows of other rooms do not — enforced by `TestCreateIfCapacityConcurrentLimit`, `TestCreateIfCapacityEnforcesSixteen`, `TestCreateIfCapacityIgnoresLeftParticipants` and `TestCreateIfCapacityScopedToRoom` (sqlite suite).
- `ClearLeftAtIfCapacity(id, maxActive)` runs one IMMEDIATE transaction: loads the participant (missing -> `domain.ErrParticipantNotFound`); a kicked participant (`kicked = 1`) is never reactivated and returns `domain.ErrParticipantKicked`; an already-active participant (`left_at IS NULL`) is an idempotent success; otherwise it counts active rows of the participant's room and clears `left_at` only when `count < maxActive`, else rolls back with `domain.ErrRoomFull` — enforced by `TestClearLeftAtIfCapacityReactivatesBelowCap`, `TestClearLeftAtIfCapacityEnforcesCap`, `TestClearLeftAtIfCapacityIdempotentWhenActive`, `TestClearLeftAtIfCapacityUnknownParticipant`, `TestClearLeftAtIfCapacityConcurrentLimit` and `TestClearLeftAtIfCapacityRejectsKicked` (sqlite suite).
- `DeleteOlderThan(roomID, maxCount)` keeps the newest `maxCount` messages and deletes the rest.
- `DeleteExpired` (rooms) deletes `expires_at < now` regardless of status — an expired closed room is reaped with cascade just like an expired open one (closing is not expiry), so a closed room never lingers past its TTL — enforced by `TestDeleteExpiredRemovesExpiredClosedRooms` (sqlite suite); (messages) deletes `created_at < now - retentionDays`.
- `CountActive` (rooms) counts `status='open' AND expires_at > now` (DeleteExpired is broader since room closing: it also reaps expired closed rooms, which this gauge never counts); (participants) counts `left_at IS NULL`; (streams) counts `ended_at IS NULL` — enforced by `TestRoomCountActive`, `TestParticipantCountActive`, `TestStreamCountActive` (sqlite suite).

## Error Propagation

| Repository condition | Returned error |
| --- | --- |
| No row on room lookup | `domain.ErrRoomNotFound` |
| No row on participant lookup | `domain.ErrParticipantNotFound` |
| No row on stream lookup | `domain.ErrStreamNotActive` |
| Claim active stream when the slot is occupied | `domain.ErrStreamSlotOccupied` — enforced by `TestClaimActiveStreamIsExclusive` (sqlite suite) |
| `CreateIfCapacity` when the room already has `maxActive` active participants | `domain.ErrRoomFull` — enforced by `TestCreateIfCapacityEnforcesSixteen` (sqlite suite) |
| `ClearLeftAtIfCapacity` when the room already has `maxActive` active participants | `domain.ErrRoomFull` — enforced by `TestClearLeftAtIfCapacityEnforcesCap` (sqlite suite) |
| `ClearLeftAtIfCapacity` on a kicked participant (`kicked = 1`) | `domain.ErrParticipantKicked` — enforced by `TestClearLeftAtIfCapacityRejectsKicked` (sqlite suite) |
| Duplicate `(room_id, client_message_id)` | `domain.ErrMessageDuplicate` — enforced by `TestChatMessageUniquePerRoom` (sqlite suite) |
| Other SQL error | wrapped with `fmt.Errorf("<query>: %w", err)` |

Services map these sentinels to handler error codes; repositories never know about HTTP.

## Breaking Change Checklist

- Add a table/column/index -> add a new numbered migration (never edit an applied migration), update `domain` types, repositories, and this contract. `TestSchemaMatchesContract` / `TestSchemaIndexes` fail until they are updated.
- Change a column type or nullability -> update scanning (`sql.NullString`), domain pointers, and JSON output.
- Change a repository interface -> update `server/internal/repository/interfaces.go`, `sqlite` implementation(s), service callers, and any test doubles.
- Change the `CountActive` definitions (what "active" means per entity) -> update the sqlite implementations, the gauge help texts in `server/internal/metrics`, and this contract.
- Change `CleanupStats` or the reporter wiring -> update `RunOnce`/`Start` in `server/internal/repository/sqlite/cleanup.go`, the `cleanupReporter` adapter in `server/cmd/server/main.go`, and this contract.
- Change the migration list registration -> update `server/cmd/server/main.go` (embedded variables + `NamedMigration` versions).
- Change timestamp format -> update writes, parsers, `api.FormatTime`, and ordering assumptions.
- Change cleanup interval or retention -> update `server/cmd/server/main.go` (interval), `config.Load` constants (`ChatRetentionDays`), and this contract.
- Change `End` state string -> update `specs/domains/streaming/stream-states.md` and client state mapping on rejoin.
