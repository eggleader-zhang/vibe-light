package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"home-hub-cloud/agent/internal/model"
)

func TestDSHIndexDiscoversNewAndResumedSessionsWithoutEvents(t *testing.T) {
	now := time.Now()
	w, table := testDSHWatcher(t, t.TempDir(), now)
	for i := range 80 {
		name := fmt.Sprintf("old-%d", i)
		path := testDSHPath(w.dir, name, "session.v4.jsonl")
		writeDSHTestLog(t, path, dshTestLines(dshTestLine(1, now, "session", "")), false)
		old := now.Add(-2 * idleTimeout)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	var index dshActivity
	index.refresh(t.Context(), w, now)
	if len(table) != 0 || len(index.cold) != 80 {
		t.Fatal("初始扫描不应重放历史会话")
	}
	path := index.cold[len(index.cold)-1]
	id := filepath.Base(filepath.Dir(path))
	writeDSHTestLog(t, path, dshTestLines(dshTestLine(2, now, "turn/start", "")), true)
	for tick := range dshColdShards {
		index.poll(t.Context(), w, now.Add(time.Duration(tick)*dshPollInterval))
	}
	assertDSHState(t, table, id, model.StateRunning, "")
	// 更新活动索引后，在已有项目下创建新会话。
	index.poll(t.Context(), w, now.Add(11*time.Second))
	fresh := testDSHPath(w.dir, "fresh", "session.v4.jsonl")
	writeDSHTestLog(t, fresh, dshTestLines(
		dshTestLine(1, now, "session", ""), dshTestLine(2, now, "turn/start", ""),
	), false)
	project := filepath.Dir(filepath.Dir(fresh))
	future := now.Add(time.Second)
	if err := os.Chtimes(project, future, future); err != nil {
		t.Fatal(err)
	}
	index.poll(t.Context(), w, now.Add(12*time.Second))
	assertDSHState(t, table, "session-fresh", model.StateRunning, "")
	writeDSHTestLog(t, fresh, dshTestLines(dshTestLine(3, now, "turn/end", "")), true)
	index.poll(t.Context(), w, now.Add(13*time.Second))
	assertDSHState(t, table, "session-fresh", model.StateIdle, "")
	if err := os.Remove(fresh); err != nil {
		t.Fatal(err)
	}
	index.poll(t.Context(), w, now.Add(dshRescanInterval+15*time.Second))
	if w.logs[fresh] != nil {
		t.Fatal("全量校准后仍保留已删除的文件")
	}
}

func TestDSHIndexBoundsActiveWatches(t *testing.T) {
	now := time.Now()
	w, _ := testDSHWatcher(t, t.TempDir(), now)
	for i := range dshWatchLimit + 20 {
		path := testDSHPath(w.dir, fmt.Sprint(i), "session.v4.jsonl")
		writeDSHTestLog(t, path, nil, false)
	}
	var index dshActivity
	index.refresh(t.Context(), w, now)
	if len(index.active) != dshWatchLimit || len(index.cold) != 20 {
		t.Fatalf("活动和冷文件数量异常 %d %d", len(index.active), len(index.cold))
	}
}

func BenchmarkDSHIdle(b *testing.B) {
	now := time.Now()
	w := &dshWatcher{dir: b.TempDir(), publish: func(dshUpdate) {}}
	defer w.close()
	for i := range 3001 {
		path := testDSHPath(w.dir, fmt.Sprint(i), "session.v4.jsonl")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0600); err != nil {
			b.Fatal(err)
		}
		if i > 0 {
			old := now.Add(-time.Hour)
			if err := os.Chtimes(path, old, old); err != nil {
				b.Fatal(err)
			}
		}
	}
	var index dshActivity
	index.refresh(b.Context(), w, now)
	b.Run("full", func(b *testing.B) {
		for b.Loop() {
			w.scan(b.Context(), now)
		}
	})
	index.refresh(b.Context(), w, now)
	b.Run("incremental", func(b *testing.B) {
		for b.Loop() {
			index.poll(b.Context(), w, now)
		}
	})
}
