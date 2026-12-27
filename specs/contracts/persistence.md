# Contract: Service Layer <-> SQLite Persistence

## Boundary Rule

Services use repository interfaces and domain values. Production SQL and the SQLite driver live in `server/internal/repository/sqlite`. Repository operations take `context.Context` first. See `TestOnlySQLitePackageImportsDriver` and `TestRepositoryInterfacesDoNotImportSQL`.

## Interfaces

| Interface | Package | Consumed By | Purpose |
| --- | --- | --- | --- |
| `RoomRepository` | `server/internal/repository/interfaces.go` | Room and stream services | Room lifecycle, counts, `UpdateBroadcast`, conditional slot claim and release, closed-room reconciliation, expiry after slot cleanup |
| `ParticipantRepository` | `server/internal/repository/interfaces.go` | Room, stream and message services | Private/public lookups, capacity-checked join and rejoin, active roster, leave, mute, kick and count |
| `StreamRepository` | `server/internal/repository/interfaces.go` | Room and stream services | Session creation, lookup by slot or ingress, state, termination and count |
| `MessageRepository` | `server/internal/repository/interfaces.go` | Message service | Insert, match retries, authorize and apply chat commands, count, trim and expire |
| `CinemaRepository` | `server/internal/repository/interfaces.go` | Cinema service | `UpdateCinema` runs a callback with a room, active roster, private snapshot and owner exit marker |

`RoomRepo` implements both room and Cinema interfaces. `StreamRepo` additionally exposes `RecoverClaims` at startup and supplies `PendingStops` to the stream worker. Cleanup uses the concrete room and message repositories.

Three repositories expose `CountActive(ctx) (int, error)`. The entry layer adapts them to `metrics.StatsSource`. The metrics package has no repository dependency. See `TestMetricsDoesNotImportOuterLayers` and the count definitions below.

## Initialization

1. `sqlite.Open(cfg.DatabasePath)` — DSN `file:<path>?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate`, `SetMaxOpenConns(1)`, `SetMaxIdleConns(1)`, ping. Pragmas travel only through the driver's `_pragma=name(value)` parameter (`modernc.org/sqlite` ignores mattn-style `_journal_mode`/`_busy_timeout` keys), so each connection runs with WAL, `busy_timeout=5000`, `foreign_keys=1` and `synchronous=NORMAL` — enforced by `TestOpenAppliesPragmas` (sqlite suite). `_txlock=immediate` makes every `BeginTx` issue `BEGIN IMMEDIATE`, taking the write lock at transaction start.
2. `sqlite.RunMigrations(db, migrations)` — creates `schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL DEFAULT (datetime('now')))`, applies each unapplied migration in a transaction, records its version. Statements are split on `;`-terminated lines; `--` comment lines and blanks are skipped. Re-running is a no-op — enforced by `TestMigrationsAreIdempotent` (sqlite suite).
3. Construct the repositories and run `RecoverClaims` before serving. Abort startup on recovery failure. One control server owns the database. Start `RetryStops` immediately and repeat every ten seconds. Closed-room reconciliation runs separately every five minutes.
4. `CleanupRunner` starts a goroutine ticking every `5m` calling `RunOnce(ctx, retentionDays)`. `RunOnce` returns `CleanupStats{DeletedRooms, DeletedMessages, RoomErrors, MessageErrors}` — rows deleted per step plus one error increment per failed step (0 when the step succeeded); `Start` takes a reporter callback that receives each pass's stats (wired in `server/cmd/server/main.go` to the `corvoicer_cleanup_deleted_total`/`corvoicer_cleanup_errors_total` metrics; a nil reporter is allowed) — enforced by `TestRunOnceReturnsCleanupStats`, `TestRunOnceReportsFailedSteps`, `TestStartReportsStatsEachPass`, `TestStartAllowsNilReporter` (sqlite suite).

Embedded migrations (registered in `server/cmd/server/main.go`):

| Version | Name | Effect |
| --- | --- | --- |
| 1 | `initial_schema` | Creates `rooms`, `participant_sessions`, `stream_sessions`, `chat_messages`, indexes |
| 2 | `drop_source_columns` | Rebuilds `stream_sessions` without `source_kind`/`source_ref`/`include_system_audio` |
| 3 | `add_muted_by_owner` | Adds `participant_sessions.muted_by_owner INTEGER NOT NULL DEFAULT 0` |
| 4 | `add_kicked` | Adds `participant_sessions.kicked INTEGER NOT NULL DEFAULT 0` |
| 5 | `room_details` | Adds `rooms.name` (empty by default, up to 80 characters) and `rooms.mode` (`stream` by default, or `cinema`). Both are non-null TEXT. Existing ownership, invitations and expiry are preserved. |
| 6 | `cinema` | Adds `cinema_sessions` keyed by `room_id` with a private JSON `snapshot` and `host_left` flag. The `cinema_host_exit` trigger marks owner leave even across a rapid rejoin. Existing rooms initialize on first access. |
| 7 | `chat` | Close [legacy rooms](../decisions/006-public-participant-identities.md), mark prior sessions kicked and left, backfill unique `participant_sessions.public_id` and preserve author keys. Add `rooms.chat_revision`, `chat_messages.revision`, `reply_to`, `mention_id`, `edited`, `deleted`, `chat_reactions` and `chat_pins`. |
| 8 | `delegation` | Add `broadcast_state` (owner, pending, accepted, revoking), private `delegate_session_id` and `broadcast_version` to rooms. Preserve existing slots. Triggers invalidate authority on explicit departure, kick or closure. |
| 9 | `chat_sequence` | Backfill insertion order by SQLite rowid within each room. Index the unique pair (room_id, sequence). Keep the revision counter at least as large as the last position. |

`UpdateBroadcast` serializes roster reads and changes with slot claims. Increment the version on each transition. A revocation with a reserved slot enters `revoking`. Conditional release restores `owner` and increments the version again. `PendingStops` selects current slots in closed or expired rooms, revocations and streams in `stopping`, `stopped` or `recovering`, plus any `recovering` row whose slot was already released (so an orphaned preparation is still ended; the worker retires no Ingress for it).

`UpdateCinema` reads the roster in public-ID order. The private snapshot contains session keys, responses, requests and ballots. A transition into `ended` invalidates any pending or accepted delegation and marks a reserved slot for retirement in the same transaction. The worker can complete retirement after a failed remote call. Room deletion cascades to the snapshot. Cinema screen reactions never enter SQLite.

Chat reactions are unique by message, public participant and emoji. A pin is unique per room. Both cascade on physical message removal. The insert trigger and transactional changes advance a room counter. Edits replace text, deletion clears text, references, reactions and any matching pin. Replies look up the source at read time. Scope checks precede writes within the same immediate transaction.

## Data Flow Across Boundary

### Schema (effective after all migrations)

The DDL lives in `server/cmd/server/migrations/`. The effective table/column set
is enforced by `TestSchemaMatchesContract`, the index set by `TestSchemaIndexes`,
and the applied migration versions by `TestMigrationsRecorded` (sqlite suite).

Tables: `rooms`, `participant_sessions`, `stream_sessions`, `chat_messages`,
`cinema_sessions`, `chat_reactions`, `chat_pins`, `schema_migrations`. Key constraints: `UNIQUE(room_id, client_message_id)` on
`chat_messages`, `CHECK(status IN ('open','closed'))`,
`CHECK(role IN ('owner','member'))`, `ON DELETE CASCADE` from `rooms` (active
because `foreign_keys=1`, so deleting a room removes its participants, streams
and messages — enforced by `TestForeignKeysEnforced`, sqlite suite).

### Conversions

- `time.Time` <-> RFC 3339 text (`UTC().Format(time.RFC3339)` on write; `time.Parse(time.RFC3339, ...)` on read).
- Nullable columns via `sql.NullString` -> pointer fields (`*time.Time`, `*string`).
- `muted_by_owner` stored as INTEGER, exposed as `bool`, default `0` — enforced by `TestMutedByOwnerDefaultsToZero` (sqlite suite).
- `kicked` stored as INTEGER, exposed as `bool`, default `0` — enforced by `TestKickedDefaultsToZero` (sqlite suite). `Kick(id)` sets `left_at = now` and `kicked = 1` in one `UPDATE` statement; a normal leave (`SetLeftAt`) never sets `kicked` — enforced by `TestKickSetsKickedAndLeftAt` and `TestSetLeftAtDoesNotKick` (sqlite suite). `GetByID`/`ListActiveByRoom` scan the column.
- On `domain.ErrMessageDuplicate`, `MatchRetry` returns only the original receipt for the same room, client ID, sender, text, reply and mention, provided the row is unedited and undeleted. Otherwise the conflict stands. Speech flags are absent from storage.
- `MessageRepo.Chat` reads one authorized snapshot. Resolve the cursor ID to the immutable `sequence` in this room. Use descending sequence for history, context, search and count retention. The insert trigger copies the initial revision to sequence. Later changes update only revision. Join authors by private key, project public identity only. Search scans visible portions of retained rows for Unicode matches.
- `End` sets `ended_at = now` and `state = 'stopped'`; active lookups use `ended_at IS NULL` (`GetByIngressID`, `GetActiveByRoom`). `GetByIngressID` backs `StreamService.EndActiveStreamByIngress`, the webhook's path into the termination sequence.
- `ClaimActiveStream` requires a free slot, open unexpired room, matching version, active membership and OBS authority in one conditional UPDATE. Insert a `provisioning` row in the same transaction. Before serving requests, `RecoverClaims` marks interrupted preparations and reconstructs missing legacy rows as `recovering`. `ClearActiveStream` only releases the matching stream ID.
- `CreateIfCapacity(p, maxActive)` runs one IMMEDIATE transaction: `SELECT COUNT(*) FROM participant_sessions WHERE room_id = ? AND left_at IS NULL`; `count >= maxActive` rolls back with `domain.ErrRoomFull` and inserts nothing; otherwise it inserts the row and commits. Active rows only (`left_at IS NULL`) count toward the cap; rows of other rooms do not — enforced by `TestCreateIfCapacityConcurrentLimit`, `TestCreateIfCapacityEnforcesSixteen`, `TestCreateIfCapacityIgnoresLeftParticipants` and `TestCreateIfCapacityScopedToRoom` (sqlite suite).
- `ClearLeftAtIfCapacity(id, maxActive)` runs one IMMEDIATE transaction: loads the participant (missing -> `domain.ErrParticipantNotFound`); a kicked participant (`kicked = 1`) is never reactivated and returns `domain.ErrParticipantKicked`; an already-active participant (`left_at IS NULL`) is an idempotent success; otherwise it counts active rows of the participant's room and clears `left_at` only when `count < maxActive`, else rolls back with `domain.ErrRoomFull` — enforced by `TestClearLeftAtIfCapacityReactivatesBelowCap`, `TestClearLeftAtIfCapacityEnforcesCap`, `TestClearLeftAtIfCapacityIdempotentWhenActive`, `TestClearLeftAtIfCapacityUnknownParticipant`, `TestClearLeftAtIfCapacityConcurrentLimit` and `TestClearLeftAtIfCapacityRejectsKicked` (sqlite suite).
- `DeleteOlderThan(roomID, maxCount)` keeps the newest `maxCount` messages and deletes the rest.
- `DeleteExpired` reaps expired rooms of either status once their slot is empty. This preserves the Ingress ID until retirement succeeds.
- `CountActive` (rooms) counts `status='open' AND expires_at > now` (DeleteExpired is broader since room closing: it also reaps expired closed rooms, which this gauge never counts); (participants) counts `left_at IS NULL`; (streams) counts `ended_at IS NULL` — enforced by `TestRoomCountActive`, `TestParticipantCountActive`, `TestStreamCountActive` (sqlite suite).

## Error Propagation

| Repository condition | Returned error |
| --- | --- |
| No row on room lookup | `domain.ErrRoomNotFound` |
| No row on participant lookup | `domain.ErrParticipantNotFound` |
| No row on stream lookup | `domain.ErrStreamNotActive` |
| Conditional slot claim updates no row (including occupied slot or changed eligibility) | `domain.ErrStreamSlotOccupied` — see `TestClaimActiveStreamIsExclusive` |
| `CreateIfCapacity` when the room already has `maxActive` active participants | `domain.ErrRoomFull` — enforced by `TestCreateIfCapacityEnforcesSixteen` (sqlite suite) |
| `ClearLeftAtIfCapacity` for a departed participant when the room already has `maxActive` active participants | `domain.ErrRoomFull` — enforced by `TestClearLeftAtIfCapacityEnforcesCap` (sqlite suite) |
| `ClearLeftAtIfCapacity` on a kicked participant (`kicked = 1`) | `domain.ErrParticipantKicked` — enforced by `TestClearLeftAtIfCapacityRejectsKicked` (sqlite suite) |
| Duplicate `(room_id, client_message_id)` | `domain.ErrMessageDuplicate` — enforced by `TestChatMessageUniquePerRoom` (sqlite suite) |
| Other SQL error | wrapped with `fmt.Errorf("<query>: %w", err)` |

Handlers map service and domain errors to HTTP codes. Repositories have no HTTP dependency.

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
