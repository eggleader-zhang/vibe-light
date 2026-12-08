package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const (
	GlobalProxy        = "global_proxy_url"
	AutoRefreshEnabled = "auto_refresh_enabled"
	AutoRefreshMinutes = "auto_refresh_minutes"
)

func (s *Store) Settings(ctx context.Context) (map[string]string, error) {
	settings := make(map[string]string)
	rows, err := s.db.QueryContext(ctx, "SELECT key,value FROM app_settings")
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, databaseError(err)
		}
		if key == GlobalProxy {
			value, err = s.openText(value, "setting:"+key)
			if err != nil {
				return nil, err
			}
		}
		settings[key] = value
	}
	return settings, databaseError(rows.Err())
}

func (s *Store) PutSettings(ctx context.Context, settings map[string]string) error {
	return transaction(ctx, s.db, func(tx *sql.Tx) error {
		now := time.Now().Unix()
		for key, value := range settings {
			if key == GlobalProxy {
				var err error
				value, err = s.sealText(value, "setting:"+key)
				if err != nil {
					return err
				}
			}
			_, err := tx.ExecContext(ctx, `
INSERT INTO app_settings(key,value,updated_at) VALUES(?,?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, key, value, now)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) EnsureSetting(ctx context.Context, key, initial string) (string, error) {
	if key == GlobalProxy {
		var err error
		initial, err = s.sealText(initial, "setting:"+key)
		if err != nil {
			return "", err
		}
	}
	var value string
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO app_settings(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO NOTHING",
			key, initial, time.Now().Unix()); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT value FROM app_settings WHERE key=?", key).Scan(&value)
	})
	if err != nil {
		return "", err
	}
	if key == GlobalProxy {
		return s.openText(value, "setting:"+key)
	}
	return value, nil
}

type Snapshot struct {
	ID          uint32
	GeneratedAt int64
	Fingerprint string
	Payload     []byte
}

func latest(row scanner) (Snapshot, error) {
	var value Snapshot
	err := row.Scan(&value.ID, &value.GeneratedAt, &value.Fingerprint, &value.Payload)
	return value, databaseError(err)
}

const latestQuery = "SELECT snapshot_id,generated_at,fingerprint,payload_json FROM usage_snapshots ORDER BY snapshot_id DESC LIMIT 1"

func (s *Store) LatestSnapshot(ctx context.Context) (Snapshot, error) {
	return latest(s.db.QueryRowContext(ctx, latestQuery))
}

func (s *Store) SaveSnapshot(ctx context.Context, at int64, fingerprint string, force bool, encode func(uint32) ([]byte, error)) (Snapshot, bool, error) {
	var value Snapshot
	committed := false
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		current, err := latest(tx.QueryRowContext(ctx, latestQuery))
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if current.ID != 0 && current.Fingerprint == fingerprint && !force {
			value = current
			return nil
		}
		var sequence uint64
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name='usage_snapshots'),0)").Scan(&sequence); err != nil {
			return err
		}
		if sequence >= 1<<32-1 {
			return ErrStorage
		}
		id := uint32(sequence + 1)
		payload, err := encode(id)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO usage_snapshots(snapshot_id,generated_at,fingerprint,payload_json) VALUES(?,?,?,?)",
			id, at, fingerprint, string(payload))
		if err == nil {
			value = Snapshot{ID: id, GeneratedAt: at, Fingerprint: fingerprint, Payload: payload}
			committed = true
		}
		return err
	})
	if err != nil {
		return Snapshot{}, false, err
	}
	return value, committed, nil
}
