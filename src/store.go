package proxy

import (
	"database/sql"
	"os"

	_ "modernc.org/sqlite"
)

const (
	storeDir = "data"
	dbFile   = "data/tokens.db"
)

// Store persists CacheEntry rows so a restart doesn't drop in-flight users'
// refreshed JWTs (their original client_token may already be invalid upstream).
type Store struct {
	db *sql.DB
}

func NewStore() (*Store, error) {
	if err := os.MkdirAll(storeDir, 0755); err != nil {
		return nil, err
	}

	db, err := sql.Open("sqlite", dbFile+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS token_cache (
			fingerprint    TEXT PRIMARY KEY,
			latest_jwt     TEXT NOT NULL,
			latest_exp     INTEGER NOT NULL,
			last_refreshed INTEGER NOT NULL,
			failures       INTEGER NOT NULL,
			state          TEXT NOT NULL
		)
	`); err != nil {
		db.Close()
		return nil, err
	}

	return &Store{db: db}, nil
}

func (s *Store) Upsert(e *CacheEntry) error {
	_, err := s.db.Exec(`
		INSERT INTO token_cache (fingerprint, latest_jwt, latest_exp, last_refreshed, failures, state)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(fingerprint) DO UPDATE SET
			latest_jwt     = excluded.latest_jwt,
			latest_exp     = excluded.latest_exp,
			last_refreshed = excluded.last_refreshed,
			failures       = excluded.failures,
			state          = excluded.state
	`, e.Fingerprint, e.LatestJWT, e.LatestExp, e.LastRefreshed, e.ConsecutiveRefreshFailures, e.State)
	return err
}

func (s *Store) LoadAll() ([]*CacheEntry, error) {
	rows, err := s.db.Query(`
		SELECT fingerprint, latest_jwt, latest_exp, last_refreshed, failures, state
		FROM token_cache
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*CacheEntry
	for rows.Next() {
		e := &CacheEntry{}
		if err := rows.Scan(&e.Fingerprint, &e.LatestJWT, &e.LatestExp, &e.LastRefreshed, &e.ConsecutiveRefreshFailures, &e.State); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}
