package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	hubcrypto "home-hub-cloud/internal/crypto"

	_ "modernc.org/sqlite"
)

var (
	ErrNotFound = errors.New("记录不存在")
	ErrConflict = errors.New("记录已存在")
	ErrStorage  = errors.New("数据库操作失败")
)

type Store struct {
	db       *sql.DB
	envelope *hubcrypto.Envelope
}

const schema = `
CREATE TABLE IF NOT EXISTS accounts (
	id TEXT PRIMARY KEY, provider_id TEXT NOT NULL, display_name TEXT NOT NULL,
	auth_mode TEXT NOT NULL, enabled INTEGER NOT NULL DEFAULT 1, sort_order INTEGER NOT NULL DEFAULT 0,
	proxy_mode TEXT NOT NULL DEFAULT 'inherit' CHECK (proxy_mode IN ('inherit','direct','custom')),
	proxy_url TEXT NOT NULL DEFAULT '', org_id TEXT NOT NULL DEFAULT '', org_name TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS credentials (
	account_id TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
	nonce BLOB NOT NULL, ciphertext BLOB NOT NULL, updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS account_states (
	account_id TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
	status TEXT NOT NULL, message TEXT NOT NULL DEFAULT '', last_success_at INTEGER NOT NULL DEFAULT 0,
	last_attempt_at INTEGER NOT NULL DEFAULT 0, last_error TEXT NOT NULL DEFAULT '',
	windows_json TEXT NOT NULL DEFAULT '[]', meta_json TEXT NOT NULL DEFAULT '{}'
);
CREATE TABLE IF NOT EXISTS usage_snapshots (
	snapshot_id INTEGER PRIMARY KEY AUTOINCREMENT CHECK (snapshot_id BETWEEN 1 AND 4294967295),
	generated_at INTEGER NOT NULL, fingerprint TEXT NOT NULL, payload_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS app_settings (
	key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS accounts_sort ON accounts(sort_order, created_at, id);
`

func Open(ctx context.Context, path string, envelope *hubcrypto.Envelope) (*Store, error) {
	if envelope == nil || path == "" {
		return nil, ErrStorage
	}
	absolute, err := filepath.Abs(path)
	if err != nil || os.MkdirAll(filepath.Dir(absolute), 0700) != nil {
		return nil, ErrStorage
	}
	file, err := os.OpenFile(absolute, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, ErrStorage
	}
	if err := file.Close(); err != nil {
		return nil, ErrStorage
	}
	dsn := url.URL{Scheme: "file", Path: absolute}
	dsn.RawQuery = url.Values{"_pragma": {"busy_timeout(5000)", "foreign_keys(ON)", "synchronous(FULL)"}}.Encode()
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, ErrStorage
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	var journalMode string
	err = db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&journalMode)
	if err == nil && journalMode != "wal" {
		err = ErrStorage
	}
	if err == nil {
		err = transaction(ctx, db, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, schema)
			return err
		})
	}
	if err != nil {
		_ = db.Close()
		return nil, databaseError(err)
	}
	return &Store{db: db, envelope: envelope}, nil
}

func (s *Store) Close() error { return databaseError(s.db.Close()) }

func transaction(ctx context.Context, db *sql.DB, apply func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return databaseError(err)
	}
	defer tx.Rollback()
	if err := apply(tx); err != nil {
		return databaseError(err)
	}
	return databaseError(tx.Commit())
}

func databaseError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, ErrNotFound):
		return ErrNotFound
	case errors.Is(err, ErrConflict):
		return ErrConflict
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	default:
		return ErrStorage
	}
}

const envelopePrefix = "enc:v1:"

func (s *Store) sealText(value, aad string) (string, error) {
	if value == "" {
		return "", nil
	}
	nonce, ciphertext, err := s.envelope.Seal([]byte(value), aad)
	if err != nil {
		return "", ErrStorage
	}
	return envelopePrefix + base64.RawStdEncoding.EncodeToString(append(nonce, ciphertext...)), nil
}

func (s *Store) openText(value, aad string) (string, error) {
	if !strings.HasPrefix(value, envelopePrefix) {
		return value, nil
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(value, envelopePrefix))
	if err != nil || len(raw) <= 12 {
		return "", ErrStorage
	}
	data, err := s.envelope.Open(raw[:12], raw[12:], aad)
	if err != nil {
		return "", ErrStorage
	}
	defer clear(data)
	return string(data), nil
}
