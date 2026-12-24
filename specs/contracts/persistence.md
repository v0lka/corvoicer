# Contract: Service Layer <-> SQLite Persistence

## Boundary Rule

The service layer depends on repository interfaces in `server/internal/repository` and passes `*domain` structs; SQL and the SQLite driver live only in `server/internal/repository/sqlite`. No other package imports `modernc.org/sqlite` or issues SQL — enforced by `TestOnlySQLitePackageImportsDriver` and `TestRepositoryInterfacesDoNotImportSQL` (architecture suite). All methods take `context.Context` first and store/return UTC timestamps as RFC 3339 text.

## Interfaces

| Interface | Package | Consumed By | Purpose |
| --- | --- | --- | --- |
| `RoomRepository` | `server/internal/repository/interfaces.go` | `RoomService`, `StreamService`, `CleanupRunner` | Rooms CRUD, active stream slot, participant count, expiry deletion |
| `ParticipantRepository` | `server/internal/repository/interfaces.go` | `RoomService`, `MessageService` | Participant sessions, `left_at`, `muted_by_owner`, active listing |
| `StreamRepository` | `server/internal/repository/interfaces.go` | `RoomService`, `StreamService`, webhook | Stream sessions, lookup by ID/ingress, state, end |
| `MessageRepository` | `server/internal/repository/interfaces.go` | `MessageService`, `CleanupRunner` | Messages create/list/count/trim/expire |

Method signatures are defined by `server/internal/repository/interfaces.go` (the
compiler enforces them).

## Initialization

1. `sqlite.Open(cfg.DatabasePath)` — DSN `file:<path>?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=on&_synchronous=NORMAL`, `SetMaxOpenConns(1)`, `SetMaxIdleConns(1)`, ping.
2. `sqlite.RunMigrations(db, migrations)` — creates `schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT DEFAULT datetime('now'))`, applies each unapplied migration in a transaction, records its version. Statements are split on `;`-terminated lines; `--` comment lines and blanks are skipped. Re-running is a no-op — enforced by `TestMigrationsAreIdempotent` (sqlite suite).
3. Repositories are constructed: `NewRoomRepo`, `NewParticipantRepo`, `NewStreamRepo`, `NewMessageRepo`.
4. `CleanupRunner` starts a goroutine ticking every `5m` calling `RunOnce(ctx, retentionDays)`.

Embedded migrations (registered in `server/cmd/server/main.go`):

| Version | Name | Effect |
| --- | --- | --- |
| 1 | `initial_schema` | Creates `rooms`, `participant_sessions`, `stream_sessions`, `chat_messages`, indexes |
| 2 | `drop_source_columns` | Rebuilds `stream_sessions` without `source_kind`/`source_ref`/`include_system_audio` |
| 3 | `add_muted_by_owner` | Adds `participant_sessions.muted_by_owner INTEGER NOT NULL DEFAULT 0` |

## Data Flow Across Boundary

### Schema (effective after all migrations)

The DDL lives in `server/cmd/server/migrations/`. The effective table/column set
is enforced by `TestSchemaMatchesContract`, the index set by `TestSchemaIndexes`,
and the applied migration versions by `TestMigrationsRecorded` (sqlite suite).

Tables: `rooms`, `participant_sessions`, `stream_sessions`, `chat_messages`,
`schema_migrations`. Key constraints: `UNIQUE(room_id, client_message_id)` on
`chat_messages`, `CHECK(status IN ('open','closed'))`,
`CHECK(role IN ('owner','member'))`, `ON DELETE CASCADE` from `rooms`.

### Conversions

- `time.Time` <-> RFC 3339 text (`UTC().Format(time.RFC3339)` on write; `time.Parse(time.RFC3339, ...)` on read).
- Nullable columns via `sql.NullString` -> pointer fields (`*time.Time`, `*string`).
- `muted_by_owner` stored as INTEGER, exposed as `bool`, default `0` — enforced by `TestMutedByOwnerDefaultsToZero` (sqlite suite).
- `ListByRoom` joins `participant_sessions` to populate `ChatMessage.DisplayName` (not stored on the message row) and returns newest-first; `before` uses the `created_at` of the cursor message.
- `End` sets `ended_at = now` and `state = 'stopped'`; active lookups use `ended_at IS NULL` (`GetByIngressID`, `GetActiveByRoom`).
- `DeleteOlderThan(roomID, maxCount)` keeps the newest `maxCount` messages and deletes the rest.
- `DeleteExpired` (rooms) deletes `expires_at < now AND status='open'`; (messages) deletes `created_at < now - retentionDays`.

## Error Propagation

| Repository condition | Returned error |
| --- | --- |
| No row on room lookup | `domain.ErrRoomNotFound` |
| No row on participant lookup | `domain.ErrParticipantNotFound` |
| No row on stream lookup | `domain.ErrStreamNotActive` |
| Duplicate `(room_id, client_message_id)` | `domain.ErrMessageDuplicate` — enforced by `TestChatMessageUniquePerRoom` (sqlite suite) |
| Other SQL error | wrapped with `fmt.Errorf("<query>: %w", err)` |

Services map these sentinels to handler error codes; repositories never know about HTTP.

## Breaking Change Checklist

- Add a table/column/index -> add a new numbered migration (never edit an applied migration), update `domain` types, repositories, and this contract. `TestSchemaMatchesContract` / `TestSchemaIndexes` fail until they are updated.
- Change a column type or nullability -> update scanning (`sql.NullString`), domain pointers, and JSON output.
- Change a repository interface -> update `server/internal/repository/interfaces.go`, `sqlite` implementation(s), service callers, and any test doubles.
- Change the migration list registration -> update `server/cmd/server/main.go` (embedded variables + `NamedMigration` versions).
- Change timestamp format -> update writes, parsers, `api.FormatTime`, and ordering assumptions.
- Change cleanup interval or retention -> update `server/cmd/server/main.go` (interval), `config.Load` constants (`ChatRetentionDays`), and this contract.
- Change `End` state string -> update `specs/domains/streaming/stream-states.md` and client state mapping on rejoin.
