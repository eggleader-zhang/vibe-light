package store

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"

	hubcrypto "home-hub-cloud/internal/crypto"
	"home-hub-cloud/internal/usage/quota"
)

func TestStorePersistence(t *testing.T) {
	ctx := t.Context()
	key, _ := hubcrypto.New("synthetic-master")
	path := filepath.Join(t.TempDir(), "nested", "hub.db")
	s, err := Open(ctx, path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	var mode string
	var fk, timeout int
	for query, output := range map[string]any{
		"PRAGMA journal_mode": &mode, "PRAGMA foreign_keys": &fk, "PRAGMA busy_timeout": &timeout,
	} {
		if err := s.db.QueryRowContext(ctx, query).Scan(output); err != nil {
			t.Fatal(err)
		}
	}
	if mode != "wal" || fk != 1 || timeout != 5000 {
		t.Fatal("SQLite PRAGMA 配置不正确")
	}
	first := Account{ID: "first", ProviderID: "kimi.coding_plan", DisplayName: "账号一", AuthMode: "token",
		Enabled: true, SortOrder: 1, ProxyMode: "custom", ProxyURL: "http://user:proxy-secret@localhost:8080"}
	second := first
	second.ID, second.DisplayName, second.SortOrder = "second", "账号二", 2
	credential := []byte("synthetic-credential")
	if err := s.CreateAccount(ctx, first, credential); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAccount(ctx, first, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("重复账号应报告冲突 %v", err)
	}
	if err := s.CreateAccount(ctx, second, nil); err != nil {
		t.Fatal(err)
	}
	var ciphertext []byte
	var rawProxy string
	if err := s.db.QueryRowContext(ctx, "SELECT ciphertext FROM credentials WHERE account_id='first'").Scan(&ciphertext); err != nil || bytes.Contains(ciphertext, credential) {
		t.Fatal("凭据没有加密存储")
	}
	if err := s.db.QueryRowContext(ctx, "SELECT proxy_url FROM accounts WHERE id='first'").Scan(&rawProxy); err != nil || rawProxy == first.ProxyURL {
		t.Fatal("代理凭据没有加密存储")
	}
	if err := s.PutCredential(ctx, "unknown", credential); !errors.Is(err, ErrStorage) {
		t.Fatal("凭据外键没有启用")
	}
	first.DisplayName = "改名"
	replacement := []byte("synthetic-replacement")
	if err := s.UpdateAccount(ctx, first, replacement); err != nil {
		t.Fatal(err)
	}
	got, err := s.Credential(ctx, first.ID)
	if err != nil || !bytes.Equal(got, replacement) {
		t.Fatal("账号和凭据同步更新失败")
	}
	if err := s.Reorder(ctx, []Order{{"second", -1}, {"unknown", 42}}); !errors.Is(err, ErrNotFound) {
		t.Fatal("排序修改应回滚")
	}
	rows, err := s.Accounts(ctx)
	if err != nil || len(rows) != 2 || rows[0].ID != first.ID || rows[0].DisplayName != "改名" ||
		rows[0].ProxyURL != first.ProxyURL || !rows[0].HasCredential || rows[1].HasCredential {
		t.Fatal("账号查询、排序或凭据状态不正确")
	}
	if err := s.Reorder(ctx, []Order{{"second", 0}, {"first", 1}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveState(ctx, first.ID, State{Status: quota.OK, LastSuccessAt: 123, LastAttemptAt: 124,
		Windows: []quota.Window{{ID: "quota", Remaining: quota.Ptr(int64(12))}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSettings(ctx, map[string]string{GlobalProxy: first.ProxyURL, AutoRefreshMinutes: "17"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, path, key)
	if err != nil {
		t.Fatal("重复迁移失败")
	}
	settings, err := s.Settings(ctx)
	if err != nil || settings[GlobalProxy] != first.ProxyURL || settings[AutoRefreshMinutes] != "17" {
		t.Fatal("应用配置没有持久化")
	}
	rows, err = s.Accounts(ctx)
	if err != nil || rows[0].ID != second.ID || rows[1].State.LastSuccessAt != 123 || len(rows[1].State.Windows) != 1 {
		t.Fatal("排序或用量状态没有持久化")
	}
	if err := s.DeleteAccount(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Credential(ctx, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("删除账号没有级联删除凭据")
	}
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM account_states").Scan(&count); err != nil || count != 0 {
		t.Fatal("删除账号没有级联删除状态")
	}
}

func TestSnapshotIDs(t *testing.T) {
	key, _ := hubcrypto.New("synthetic-master")
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "hub.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.LatestSnapshot(t.Context()); !errors.Is(err, ErrNotFound) {
		t.Fatal("新库已有快照")
	}
	build := func(uint32) ([]byte, error) { return []byte(`{"schemaVersion":2}`), nil }
	for _, tc := range []struct {
		hash  string
		force bool
		id    uint32
		saved bool
	}{{"a", false, 1, true}, {"a", false, 1, false}, {"b", false, 2, true}, {"b", true, 3, true}} {
		got, saved, err := s.SaveSnapshot(t.Context(), 123, tc.hash, tc.force, build)
		if err != nil || saved != tc.saved || got.ID != tc.id {
			t.Fatalf("快照保存或去重失败 %v", err)
		}
	}
	got, err := s.LatestSnapshot(t.Context())
	if err != nil || got.ID != 3 || got.Fingerprint != "b" || !bytes.Equal(got.Payload, []byte(`{"schemaVersion":2}`)) {
		t.Fatal("读取最新快照失败")
	}
}
