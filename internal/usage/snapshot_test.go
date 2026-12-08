package usage

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"home-hub-cloud/internal/store"
	"home-hub-cloud/internal/usage/providers"
	"home-hub-cloud/internal/usage/quota"
)

func TestV2ProtocolFixture(t *testing.T) {
	fixture, err := os.ReadFile("testdata/valid-generic-v2.wire.json")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("testdata/v2-transfer-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		SchemaVersion int
		PayloadLength int
		PayloadCRC32  uint32
		Cases         []struct {
			ChunkPayloadSize int
			ChunkCount       int
			BeginHex         string
			FirstChunkHex    string
			LastChunkHex     string
			CommitHex        string
		}
	}
	var snapshot Snapshot
	if json.Unmarshal(data, &vectors) != nil || json.Unmarshal(fixture, &snapshot) != nil {
		t.Fatal("协议测试向量格式无效")
	}
	encoded, err := snapshot.Encode()
	if err != nil || !bytes.Equal(encoded, fixture) || len(encoded) != vectors.PayloadLength || crc32.ChecksumIEEE(encoded) != vectors.PayloadCRC32 ||
		snapshot.SchemaVersion != 2 || vectors.SchemaVersion != SchemaVersion {
		t.Fatalf("Schema v2 字节编码或 CRC 不一致 %v", err)
	}
	display := snapshot.Subscriptions[0].Limits[1].Display
	if display.Amount != "0.0001" || display.Currency != "CNY" ||
		snapshot.Subscriptions[2].Limits[0].Display.Role != "future_role" {
		t.Fatal("Schema v2 精确金额或可扩展的显示角色丢失")
	}
	for _, tc := range vectors.Cases {
		begin, first, last, commit := hexBytes(t, tc.BeginHex), hexBytes(t, tc.FirstChunkHex), hexBytes(t, tc.LastChunkHex), hexBytes(t, tc.CommitHex)
		chunks := (len(encoded) + tc.ChunkPayloadSize - 1) / tc.ChunkPayloadSize
		if len(begin) != 24 || int(binary.LittleEndian.Uint16(begin[20:22])) != SchemaVersion ||
			binary.LittleEndian.Uint32(begin[8:12]) != snapshot.ID || binary.LittleEndian.Uint32(begin[12:16]) != uint32(len(encoded)) ||
			binary.LittleEndian.Uint32(begin[16:20]) != vectors.PayloadCRC32 ||
			chunks != tc.ChunkCount || int(binary.LittleEndian.Uint16(commit[8:10])) != chunks ||
			!bytes.Equal(first[12:], encoded[:tc.ChunkPayloadSize]) ||
			!bytes.Equal(last[12:], encoded[(chunks-1)*tc.ChunkPayloadSize:]) {
			t.Fatal("快照和小端传输测试向量不一致")
		}
	}
}

func hexBytes(t *testing.T, value string) []byte {
	t.Helper()
	data, err := hex.DecodeString(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSnapshotCapacityUTF8AndFingerprint(t *testing.T) {
	now := time.Unix(1792416000, 0)
	empty, err := BuildSnapshot(nil, now)
	payload, _ := empty.Encode()
	if err != nil || string(payload) != `{"schemaVersion":2,"snapshotId":1,"generatedAt":1792416000,"subscriptions":[]}` {
		t.Fatal("空快照格式不正确")
	}
	windows := make([]quota.Window, 0, 12)
	for i := range 12 {
		windows = append(windows, quota.Window{
			ID: fmt.Sprintf("MODEL_WINDOW_%d", i), Label: "GPT Ultra Plus / " + strings.Repeat("字large", 9),
			Kind: strings.Repeat("x", 25), Unit: strings.Repeat("y", 25), PoolID: strings.Repeat("pool_name_", 12),
			Used: quota.Ptr(int64(12345)), Limit: quota.Ptr(int64(20000)), Percent: quota.Ptr(int64(7)),
			Remaining: quota.Ptr(int64(4523)), ResetAt: quota.Ptr(int64(4049999999)), Status: quota.OK, Blocking: true,
			DisplayAmount: "23233333333333333333333333.01234567890123 CNY",
		})
	}
	records := make([]store.Record, 0, 20)
	for i := range 20 {
		records = append(records, store.Record{Account: store.Account{ID: fmt.Sprintf("account-%02d", i), Enabled: i != 0,
			ProviderID: providers.Kimi, DisplayName: "A" + strings.Repeat("开发配额", 9)},
			State: store.State{Status: quota.OK, LastSuccessAt: 1792415940, Windows: windows,
				Meta: quota.Metadata{Source: strings.Repeat("x", 90)}}})
	}
	snap, err := BuildSnapshot(records, now)
	if err != nil || snap.SchemaVersion != 2 || len(snap.Subscriptions) != 16 {
		t.Fatalf("快照数量限制错误 %v", err)
	}
	data, err := snap.Encode()
	if err != nil || !utf8.Valid(data) || len(data) > MaxSnapshotBytes || len(data) < 14000 {
		t.Fatalf("快照字节容量或 UTF-8 错误，长度 %d，错误 %v", len(data), err)
	}
	for _, sub := range snap.Subscriptions {
		if sub.AccountID == "account-00" || !utf8.ValidString(sub.Name) || len(sub.Name) != 46 || !strings.HasPrefix(sub.Name, "A开发") ||
			len(sub.Source) > 32 || len(sub.Message) > 96 || !strings.Contains(sub.Message, "see web") ||
			len(sub.Limits) > 8 || len(sub.Limits)+sub.OmittedWindows != 12 {
			t.Fatal("订阅字段长度、中文截断或省略数量错误")
		}
		for i, w := range sub.Limits {
			if !quota.Identifier.MatchString(w.ID) || !quota.Identifier.MatchString(w.PoolID) ||
				len(w.Label) > 48 || len(w.Kind) > 24 || len(w.Unit) > 16 ||
				w.Display == nil || len(w.Display.ValueText) > 64 || len(w.Display.GroupTitle) > 48 ||
				w.Display.GroupTitle != "GPT Ultra Plus" || w.Display.Overview == nil || *w.Display.Overview != (i < 2) {
				t.Fatal("窗口字段长度、分组或概览标识错误")
			}
		}
	}
	if len(records[1].State.Windows) != 12 || records[1].State.Windows[0].DisplayAmount == "" {
		t.Fatal("裁剪改变了完整缓存")
	}
	fingerprint, err := snap.Fingerprint()
	snap.ID, snap.GeneratedAt = 500, now.Unix()+123
	same, _ := snap.Fingerprint()
	snap.Subscriptions[0].LastUpdatedAt++
	changed, _ := snap.Fingerprint()
	if err != nil || fingerprint != same || changed == fingerprint {
		t.Fatal("内容指纹没有按 v2 时间规则计算")
	}
}

func TestWebInstructionsInDeviceSnapshot(t *testing.T) {
	if got := summary(Subscription{Status: quota.AuthRequired}); got != "Sign in or update credentials on the web" {
		t.Fatalf("授权说明有误：%q", got)
	}
	if got := summary(Subscription{Status: quota.Error}); got != "Usage unavailable; see web for details" {
		t.Fatalf("错误说明有误：%q", got)
	}
	display := windowDisplay(quota.Window{Status: quota.AuthRequired, DisplayAmount: strings.Repeat("1", 50)})
	if display.ValueText != "See web for exact value" {
		t.Fatalf("窗口说明有误：%+v", display)
	}
	display = windowDisplay(quota.Window{Status: quota.AuthRequired})
	if display.ValueText != "See web for details" || display.StatusText != "Sign in on the web" {
		t.Fatalf("需授权窗口说明有误：%+v", display)
	}
}

func TestPresentationPolicyAndAvailability(t *testing.T) {
	draw := func(id, kind, pool string, blocking bool, status quota.Status) quota.Window {
		return quota.Window{ID: id, Label: "GPT / 周限额", Kind: kind, PoolID: pool, Blocking: blocking,
			Status: status, Unit: "credits", Remaining: quota.Ptr(int64(0))}
	}
	wallet := draw("credits", "prepaid", "", false, quota.OK)
	wallet.DisplayAmount = "0.0001 USD"
	blocking := draw("weekly", "calendar", "pool-a", true, quota.RateLimited)
	alternative := draw("pool-b-week", "calendar", "pool-b", true, quota.OK)
	reset := draw("available_resets", "informational", "", false, quota.OK)
	reset.Unit = "resets"
	review := draw("review", "rolling", "code_review", false, quota.RateLimited)
	obsolete := draw("extra_spending_cap", "spending_cap", "", false, quota.RateLimited)
	status, _ := quota.Availability([]quota.Window{blocking, alternative}, nil)
	if status != quota.OK {
		t.Fatal("独立额度池限流不应阻塞其他池")
	}
	status, _ = quota.Availability([]quota.Window{blocking, wallet}, quota.Ptr(true))
	if status != quota.OK {
		t.Fatal("额外用量开关启用时应识别亚分余额")
	}
	record := store.Record{Account: store.Account{ID: "codex", ProviderID: providers.Codex, Enabled: true},
		State: store.State{Status: quota.OK, Windows: []quota.Window{wallet, reset, blocking, alternative, review, obsolete}}}
	sub := project(record)
	if len(sub.Limits) != 5 || sub.Limits[0].ID != "weekly" || sub.Limits[1].Display.GroupTitle != "Resets" ||
		sub.Limits[2].Display.GroupTitle != "Balance" || sub.Limits[2].Display.Amount != "0.0001" ||
		sub.Message != "Some model pools limited; other pools available" {
		t.Fatal("Codex 额度排序、分组、精确金额或提示不正确")
	}
	ollama := store.Record{Account: store.Account{ID: "ollama", ProviderID: providers.Ollama, Enabled: true},
		State: store.State{Status: quota.OK, Windows: []quota.Window{wallet, draw("monthly", "billing", "", true, quota.RateLimited)}}}
	sub = project(ollama)
	if len(sub.Limits) != 1 || sub.Status != quota.RateLimited || sub.Limits[0].Label != "Monthly balance" {
		t.Fatal("Ollama 展示套餐内月度余额规则不正确")
	}
}
