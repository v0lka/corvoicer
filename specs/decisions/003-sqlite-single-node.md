# ADR-003: SQLite single-node persistence

## Status

Accepted

## Context

The Control API must persist rooms, participant sessions, stream sessions and chat messages. The product is a single-node, invite-only application without accounts, expected to run on one server with modest concurrency (up to 16 participants per room). The deployment model is one binary plus one data directory (`DEPLOY.md`). A separate database server would add operational dependencies to an otherwise self-contained deployment.

## Decision

Use **SQLite** as the only persistent store for the Control API, accessed through `modernc.org/sqlite` (pure-Go driver, no cgo) with a single connection (`SetMaxOpenConns(1)`), WAL journal mode, `busy_timeout=5000`, `foreign_keys=on` and `synchronous=NORMAL` (`server/internal/repository/sqlite/connection.go`). Schema changes are applied on startup via embedded, versioned SQL migrations tracked in `schema_migrations` (`server/internal/repository/sqlite/migrations.go`). The Control API does not use PostgreSQL or Redis directly; Redis is only a LiveKit dependency.

## Consequences

- Deployment is one binary plus one database file (plus backups), and the schema evolves with the binary.
- All database access is serialized through one connection, so write concurrency is bounded; this matches the single-node scale but means long queries block other writes.
- Horizontal scaling of the Control API is not possible without replacing the storage layer (a live stream slot is represented by a single row, `rooms.active_stream_session_id`).
- Time values are stored as RFC 3339 text and parsed on read; queries depend on lexicographic ordering of that format.

## Alternatives Considered

- **PostgreSQL** — rejected: adds an external database service to install, secure and back up for a single-node product whose workload fits in one file.
- **Redis (or another in-memory store) for state** — rejected: durability and query needs (chat history, retention cleanup) require the database; Redis is already present as a LiveKit dependency and is not used by the Control API.
- **Embedded key-value store (BoltDB/Badger)** — rejected: the data is relational (rooms, participants, streams, messages with foreign keys and constraints), which SQLite expresses directly.
- **MySQL/MariaDB** — rejected: same operational overhead as PostgreSQL with no benefit for this workload.
