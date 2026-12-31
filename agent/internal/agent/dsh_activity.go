package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

const (
	dshWatchLimit     = 64
	dshRescanInterval = 30 * time.Second
	dshColdShards     = 20
)

// kqueue 为监听对象保留文件描述符。只监听最近的日志，避免为历史目录中
// 每个文件都占用句柄。无文件通知或超出上限时仍然有分片轮询和定期全量校准。
type dshActivity struct {
	watcher *fsnotify.Watcher
	watched map[string]os.FileInfo
	active  []string
	cold    []string
	cursor  int
	rescan  time.Time
}

func sameDSHFile(previous, current os.FileInfo) bool {
	if previous == nil || current == nil {
		return previous == nil && current == nil
	}
	return previous.Size() == current.Size() && previous.ModTime().Equal(current.ModTime()) &&
		os.SameFile(previous, current)
}

func (a *dshActivity) refresh(ctx context.Context, w *dshWatcher, now time.Time) {
	w.scan(ctx, now)
	if ctx.Err() != nil {
		return
	}
	a.rescan = now.Add(dshRescanInterval)
	a.active, a.cold, a.cursor = a.active[:0], a.cold[:0], 0
	for path, log := range w.logs {
		if log.info != nil && now.Sub(log.info.ModTime()) <= idleTimeout {
			a.active = append(a.active, path)
		} else {
			a.cold = append(a.cold, path)
		}
	}
	slices.SortFunc(a.active, func(p, q string) int {
		if order := w.logs[q].info.ModTime().Compare(w.logs[p].info.ModTime()); order != 0 {
			return order
		}
		return strings.Compare(p, q)
	})
	if len(a.active) > dshWatchLimit {
		a.cold = append(a.cold, a.active[dshWatchLimit:]...)
		a.active = a.active[:dshWatchLimit]
	}
	desired := make(map[string]os.FileInfo, len(a.active))
	for _, path := range a.active {
		desired[path] = w.logs[path].info
		session := filepath.Dir(path)
		w.dirs[session], _ = os.Lstat(session)
	}
	if a.watcher == nil {
		return
	}
	for path, info := range a.watched {
		if fresh := desired[path]; fresh == nil || !os.SameFile(info, fresh) {
			_ = a.watcher.Remove(path)
			delete(a.watched, path)
		}
	}
	for path, info := range desired {
		if a.watched[path] == nil && a.watcher.Add(path) == nil {
			if a.watched == nil {
				a.watched = make(map[string]os.FileInfo)
			}
			a.watched[path] = info
		}
	}
}

// 在原文件上增量读取。替换、截断和压缩帧的处理与全量扫描共用一套逻辑。
func (w *dshWatcher) checkFile(ctx context.Context, path string) bool {
	log := w.logs[path]
	if log == nil || ctx.Err() != nil {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || sameDSHFile(log.info, info) {
		return false
	}
	w.readLog(ctx, path, log, strings.HasSuffix(path, ".zstd"))
	return true
}

func (a *dshActivity) poll(ctx context.Context, w *dshWatcher, now time.Time) {
	if !now.Before(a.rescan) {
		a.refresh(ctx, w, now)
		return
	}
	for path, previous := range w.dirs {
		if ctx.Err() != nil {
			return
		}
		var info os.FileInfo
		if path == w.dir {
			info, _ = os.Stat(path)
		} else {
			info, _ = os.Lstat(path)
		}
		if !sameDSHFile(previous, info) {
			a.refresh(ctx, w, now)
			return
		}
	}
	// 对注册通知前的写入、漏报及监听失败也保持原有的活动会话延迟上限。
	for _, path := range a.active {
		w.checkFile(ctx, path)
	}
	// 冷日志可能在原地恢复写入，不一定会更改目录时间戳。
	n := (len(a.cold) + dshColdShards - 1) / dshColdShards
	for range n {
		path := a.cold[a.cursor]
		a.cursor = (a.cursor + 1) % len(a.cold)
		if w.checkFile(ctx, path) {
			a.rescan = now
		}
	}
}

func (w *dshWatcher) run(ctx context.Context, interval time.Duration) {
	defer w.close()
	watcher, _ := fsnotify.NewWatcher()
	var events <-chan fsnotify.Event
	var failures <-chan error
	if watcher != nil {
		defer watcher.Close()
		events, failures = watcher.Events, watcher.Errors
	}
	activity := dshActivity{watcher: watcher}
	activity.refresh(ctx, w, time.Now())
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	// 合并一次写入产生的重复通知，压缩日志在帧尚未写完时留待下次读取。
	dirty := make(map[string]bool)
	var wake <-chan time.Time
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if event.Has(fsnotify.Remove) || event.Has(fsnotify.Rename) {
				activity.rescan = time.Time{}
			} else if activity.watched[event.Name] != nil {
				dirty[event.Name] = true
				if wake == nil {
					wake = time.After(40 * time.Millisecond)
				}
			}
		case _, ok := <-failures:
			if !ok {
				failures = nil
				continue
			}
			activity.rescan = time.Time{}
		case <-wake:
			for path := range dirty {
				w.checkFile(ctx, path)
			}
			clear(dirty)
			wake = nil
		case now := <-ticker.C:
			activity.poll(ctx, w, now)
		}
	}
}
