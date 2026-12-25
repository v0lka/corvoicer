package sqlite

import (
	"database/sql"
	"fmt"
	"log/slog"

	_ "modernc.org/sqlite"
)

// dsn builds the connection string for modernc.org/sqlite. That driver applies
// pragmas only through `_pragma` query parameters (one PRAGMA per occurrence:
// `_pragma=name(value)`); mattn-style parameters such as `_journal_mode` or
// `_busy_timeout` are silently ignored and must not be used.
//
// `_txlock=immediate` makes every BeginTx issue BEGIN IMMEDIATE, so a
// transaction takes the write lock up front instead of upgrading a read
// lock mid-transaction (which fails with SQLITE_BUSY under concurrency).
func dsn(dbPath string) string {
	return "file:" + dbPath +
		"?_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=foreign_keys(1)" +
		"&_pragma=synchronous(NORMAL)" +
		"&_txlock=immediate"
}

func Open(dbPath string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", dsn(dbPath))
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	slog.Info("sqlite database opened", "path", dbPath)
	return db, nil
}
