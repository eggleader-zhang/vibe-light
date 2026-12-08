package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"home-hub-cloud/internal/usage/quota"

	"modernc.org/sqlite"
)

type Account struct {
	ID          string `json:"id"`
	ProviderID  string `json:"providerId"`
	DisplayName string `json:"displayName"`
	AuthMode    string `json:"authMode"`
	Enabled     bool   `json:"enabled"`
	SortOrder   int64  `json:"sortOrder"`
	ProxyMode   string `json:"proxyMode"`
	ProxyURL    string `json:"-"`
	OrgID       string `json:"orgId"`
	OrgName     string `json:"orgName"`
	CreatedAt   int64  `json:"createdAt"`
	UpdatedAt   int64  `json:"updatedAt"`
}

type State struct {
	Status        quota.Status   `json:"status"`
	Message       string         `json:"message,omitempty"`
	LastSuccessAt int64          `json:"lastSuccessAt"`
	LastAttemptAt int64          `json:"lastAttemptAt"`
	LastError     string         `json:"lastError,omitempty"`
	Windows       []quota.Window `json:"windows"`
	Meta          quota.Metadata `json:"meta"`
}

type Record struct {
	Account
	HasCredential bool
	State         State
}

const selectAccount = `
SELECT a.id,a.provider_id,a.display_name,a.auth_mode,a.enabled,a.sort_order,a.proxy_mode,a.proxy_url,
       a.org_id,a.org_name,a.created_at,a.updated_at,c.account_id IS NOT NULL,
       COALESCE(s.status,''),COALESCE(s.message,''),COALESCE(s.last_success_at,0),
       COALESCE(s.last_attempt_at,0),COALESCE(s.last_error,''),COALESCE(s.windows_json,'[]'),
       COALESCE(s.meta_json,'{}')
FROM accounts a
LEFT JOIN credentials c ON c.account_id=a.id
LEFT JOIN account_states s ON s.account_id=a.id
`

type scanner interface{ Scan(...any) error }

func (s *Store) scanAccount(row scanner) (Record, error) {
	var record Record
	var windows, meta string
	err := row.Scan(
		&record.ID, &record.ProviderID, &record.DisplayName, &record.AuthMode, &record.Enabled,
		&record.SortOrder, &record.ProxyMode, &record.ProxyURL, &record.OrgID, &record.OrgName,
		&record.CreatedAt, &record.UpdatedAt, &record.HasCredential,
		&record.State.Status, &record.State.Message, &record.State.LastSuccessAt,
		&record.State.LastAttemptAt, &record.State.LastError, &windows, &meta,
	)
	if err != nil {
		return Record{}, databaseError(err)
	}
	record.ProxyURL, err = s.openText(record.ProxyURL, "account-proxy:"+record.ID)
	if err != nil || json.Unmarshal([]byte(windows), &record.State.Windows) != nil ||
		json.Unmarshal([]byte(meta), &record.State.Meta) != nil {
		return Record{}, ErrStorage
	}
	if record.State.Windows == nil {
		record.State.Windows = []quota.Window{}
	}
	return record, nil
}

func (s *Store) Account(ctx context.Context, id string) (Record, error) {
	return s.scanAccount(s.db.QueryRowContext(ctx, selectAccount+"WHERE a.id=?", id))
}

func (s *Store) Accounts(ctx context.Context) ([]Record, error) {
	records := make([]Record, 0)
	rows, err := s.db.QueryContext(ctx, selectAccount+"ORDER BY a.sort_order,a.created_at,a.id")
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		record, err := s.scanAccount(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, databaseError(rows.Err())
}

func (s *Store) CreateAccount(ctx context.Context, a Account, credential []byte) error {
	now := time.Now().Unix()
	proxyURL, err := s.sealText(a.ProxyURL, "account-proxy:"+a.ID)
	if err != nil {
		return err
	}
	return transaction(ctx, s.db, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO accounts(id,provider_id,display_name,auth_mode,enabled,sort_order,proxy_mode,proxy_url,org_id,org_name,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, a.ID, a.ProviderID, a.DisplayName, a.AuthMode, a.Enabled,
			a.SortOrder, a.ProxyMode, proxyURL, a.OrgID, a.OrgName, now, now)
		if err != nil {
			var sqliteErr *sqlite.Error
			if errors.As(err, &sqliteErr) && sqliteErr.Code() == 1555 {
				return ErrConflict
			}
			return err
		}
		return s.replaceCredential(ctx, tx, a.ID, credential)
	})
}

// UpdateAccount 将账号和更新后的凭据一起提交。空切片删除凭据，nil 表示保留。
func (s *Store) UpdateAccount(ctx context.Context, a Account, credential []byte) error {
	proxyURL, err := s.sealText(a.ProxyURL, "account-proxy:"+a.ID)
	if err != nil {
		return err
	}
	return transaction(ctx, s.db, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
UPDATE accounts SET display_name=?,auth_mode=?,enabled=?,sort_order=?,proxy_mode=?,proxy_url=?,org_id=?,org_name=?,updated_at=? WHERE id=?`,
			a.DisplayName, a.AuthMode, a.Enabled, a.SortOrder, a.ProxyMode, proxyURL, a.OrgID, a.OrgName, time.Now().Unix(), a.ID)
		if err = changed(result, err); err != nil {
			return err
		}
		if err := s.replaceCredential(ctx, tx, a.ID, credential); err != nil || credential == nil {
			return err
		}
		status := quota.Stale
		if len(credential) == 0 {
			status = quota.AuthRequired
		}
		_, err = tx.ExecContext(ctx, "UPDATE account_states SET status=?,message='',last_error='' WHERE account_id=?", status, a.ID)
		return err
	})
}

func (s *Store) DeleteAccount(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, "DELETE FROM accounts WHERE id=?", id)
	return changed(result, err)
}

type Order struct {
	AccountID string `json:"accountId"`
	SortOrder int64  `json:"sortOrder"`
}

func (s *Store) Reorder(ctx context.Context, order []Order) error {
	return transaction(ctx, s.db, func(tx *sql.Tx) error {
		now := time.Now().Unix()
		for _, row := range order {
			result, err := tx.ExecContext(ctx, "UPDATE accounts SET sort_order=?,updated_at=? WHERE id=?", row.SortOrder, now, row.AccountID)
			if err := changed(result, err); err != nil {
				return err
			}
		}
		return nil
	})
}

func changed(result sql.Result, err error) error {
	if err != nil {
		return databaseError(err)
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return databaseError(err)
}

func (s *Store) Credential(ctx context.Context, id string) ([]byte, error) {
	var nonce, ciphertext []byte
	err := s.db.QueryRowContext(ctx, "SELECT nonce,ciphertext FROM credentials WHERE account_id=?", id).Scan(&nonce, &ciphertext)
	if err != nil {
		return nil, databaseError(err)
	}
	data, err := s.envelope.Open(nonce, ciphertext, id)
	return data, databaseError(err)
}

func (s *Store) PutCredential(ctx context.Context, id string, data []byte) error {
	if data == nil {
		return ErrStorage
	}
	return transaction(ctx, s.db, func(tx *sql.Tx) error {
		return s.replaceCredential(ctx, tx, id, data)
	})
}

func (s *Store) replaceCredential(ctx context.Context, tx *sql.Tx, id string, data []byte) error {
	if data == nil {
		return nil
	}
	if len(data) == 0 {
		_, err := tx.ExecContext(ctx, "DELETE FROM credentials WHERE account_id=?", id)
		return err
	}
	nonce, ciphertext, err := s.envelope.Seal(data, id)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO credentials(account_id,nonce,ciphertext,updated_at) VALUES(?,?,?,?)
ON CONFLICT(account_id) DO UPDATE SET nonce=excluded.nonce,ciphertext=excluded.ciphertext,updated_at=excluded.updated_at`,
		id, nonce, ciphertext, time.Now().Unix())
	return err
}

func (s *Store) SaveState(ctx context.Context, id string, state State) error {
	if state.Windows == nil {
		state.Windows = []quota.Window{}
	}
	windows, err := json.Marshal(state.Windows)
	if err != nil {
		return ErrStorage
	}
	meta, err := json.Marshal(state.Meta)
	if err != nil {
		return ErrStorage
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO account_states(account_id,status,message,last_success_at,last_attempt_at,last_error,windows_json,meta_json)
VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(account_id) DO UPDATE SET status=excluded.status,message=excluded.message,
last_success_at=excluded.last_success_at,last_attempt_at=excluded.last_attempt_at,
last_error=excluded.last_error,windows_json=excluded.windows_json,meta_json=excluded.meta_json`,
		id, state.Status, state.Message, state.LastSuccessAt, state.LastAttemptAt, state.LastError, string(windows), string(meta))
	return databaseError(err)
}
