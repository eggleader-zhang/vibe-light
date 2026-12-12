package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"home-hub-cloud/agent/internal/model"
	"home-hub-cloud/agent/internal/testhttp"
)

func TestDSHWatchTurns(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	at := now.Add(-time.Second)
	w, table := testDSHWatcher(t, t.TempDir(), now)
	path := testDSHPath(w.dir, "主会话", "session.v4.jsonl.zstd")
	encoder := testDSHEncoder(t)
	appendFrame := func(lines ...string) {
		t.Helper()
		writeDSHTestLog(t, path, encoder.EncodeAll(dshTestLines(lines...), nil), true)
		w.scan(t.Context(), now)
	}
	appendFrame(
		dshTestLine(1, at.Add(-2*time.Second), "session", `,"id":"主会话","cwd":"D:\\开发\\云端项目\\"`),
		fmt.Sprintf(`{"type":"session/title","seq":2,"time":%d,"data":{"title":"调研\n中文标题"}}`, at.Add(-time.Second).Unix()),
		fmt.Sprintf(`{"type":"turn/start","seq":3,"time":%q}`, at.Format(time.RFC3339Nano)),
	)
	got := assertDSHState(t, table, "主会话", model.StateRunning, "")
	if got.Project != "云端项目" || got.Title != "调研 中文标题" || got.UpdatedAt != at.Unix() {
		t.Fatalf("首帧会话元数据有误，得到 %+v", got)
	}
	for i, test := range []struct {
		kind, fields string
		state        model.State
		detail       string
	}{
		{"approval/asked", `,"data":{"id":"授权甲","toolName":"Bash"}`, model.StateWaitingInput, "等待授权: Bash"},
		{"session/title", `,"data":{"title":"等待时改名"}`, model.StateWaitingInput, "等待授权: Bash"},
		{"step/start", "", model.StateWaitingInput, "等待授权: Bash"},
		{"approval/decided", `,"data":{"id":"授权甲"}`, model.StateRunning, ""},
		{"tool/call", `,"data":{"name":"ask_user_question","callId":"问甲"}`, model.StateWaitingInput, "等待用户回答"},
		{"tool/result", `,"data":{"callId":"其他工具"}`, model.StateWaitingInput, "等待用户回答"},
		{"tool/result", `,"sourceEventSeqs":[8]`, model.StateRunning, ""},
		{"tool/call", `,"data":{"name":"ask_user","callId":"问乙"}`, model.StateWaitingInput, "等待用户回答"},
		{"approval/asked", `,"data":{"id":"授权乙","toolName":"Shell"}`, model.StateWaitingInput, "等待授权: Shell"},
		{"approval/asked", "", model.StateWaitingInput, "等待工具授权"},
		{"approval/decided", `,"data":{"id":"13"}`, model.StateWaitingInput, "等待授权: Shell"},
		{"approval/decided", `,"data":{"id":"授权乙"}`, model.StateWaitingInput, "等待用户回答"},
		{"tool/result", `,"data":{"callId":"问乙"}`, model.StateRunning, ""},
		{"tool/call", `,"data":{"name":"ask_user"}`, model.StateWaitingInput, "等待用户回答"},
		{"tool/result", `,"data":{"name":"其他工具"}`, model.StateWaitingInput, "等待用户回答"},
		{"tool/result", "", model.StateRunning, ""},
		{"tool/call", `,"data":{"name":"编译"}`, model.StateRunning, "工具 编译"},
		{"approval/asked", `,"data":{"id":"旧回合"}`, model.StateWaitingInput, "等待工具授权"},
		{"turn/start", "", model.StateRunning, ""},
		{"assistant/attempt", "", model.StateRunning, ""},
		{"job/registered", `,"data":{"jobId":"任务甲"}`, model.StateRunning, ""},
		{"job/registered", `,"data":{"jobId":"任务乙"}`, model.StateRunning, ""},
		{"tool/call", `,"data":{"name":"ask_user","callId":"回合末提问"}`, model.StateWaitingInput, "等待用户回答"},
		{"turn/end", "", model.StateRunning, "后台任务运行中"},
		{"job/settled", `,"data":{"jobId":"任务甲"}`, model.StateRunning, "后台任务运行中"},
		{"approval/asked", `,"data":{"id":"后台授权"}`, model.StateWaitingInput, "等待工具授权"},
		{"job/settled", `,"data":{"jobId":"任务乙"}`, model.StateIdle, ""},
	} {
		seq := i + 4
		appendFrame(dshTestLine(seq, now, test.kind, test.fields))
		if got := assertDSHState(t, table, "主会话", test.state, test.detail); got.Title != "等待时改名" && seq >= 5 {
			t.Fatalf("事件 %d %s 后标题错误，得到 %+v", seq, test.kind, got)
		}
	}
}

func TestDSHZstdFrameBoundaries(t *testing.T) {
	now := time.Now()
	w, table := testDSHWatcher(t, t.TempDir(), now)
	path := testDSHPath(w.dir, "多帧", "session.v4.jsonl.zstd")
	encoder := testDSHEncoder(t)
	frame := func(lines ...string) []byte { return encoder.EncodeAll(dshTestLines(lines...), nil) }
	first := frame(dshTestLine(1, now, "session", `,"id":"多帧"`), dshTestLine(2, now, "turn/start", ""))
	writeDSHTestLog(t, path, first, false)
	w.scan(t.Context(), now)
	assertDSHState(t, table, "多帧", model.StateRunning, "")
	second := frame(dshTestLine(3, now, "approval/asked", `,"data":{"id":"审批","toolName":"Bash"}`))
	third := frame(dshTestLine(4, now, "session/title", `,"data":{"title":"已完成的帧"}`))
	last := frame(dshTestLine(5, now, "approval/decided", `,"data":{"id":"审批"}`))
	writeDSHTestLog(t, path, bytes.Join([][]byte{second, third}, nil), true)
	boundary := int64(len(first) + len(second) + len(third))
	previous := 0
	for _, end := range []int{2, len(last) / 2, len(last) - 1} {
		writeDSHTestLog(t, path, last[previous:end], true)
		previous = end
		w.scan(t.Context(), now)
		got := assertDSHState(t, table, "多帧", model.StateWaitingInput, "等待授权: Bash")
		if offset := w.logs[path].offset; offset != boundary || got.Title != "已完成的帧" {
			t.Fatalf("尾帧写入 %d 字节后，偏移为 %d，期望 %d，会话 %+v", end, offset, boundary, got)
		}
	}
	writeDSHTestLog(t, path, last[previous:], true)
	w.scan(t.Context(), now)
	assertDSHState(t, table, "多帧", model.StateRunning, "")
	if offset := w.logs[path].offset; offset != boundary+int64(len(last)) {
		t.Fatalf("尾帧补齐后偏移为 %d，期望 %d", offset, boundary+int64(len(last)))
	}

	// 校验和损坏的完整帧不会提交其中解码出的事件。
	stop := frame(dshTestLine(6, now, "turn/end", ""))
	corrupt := bytes.Clone(stop)
	corrupt[len(corrupt)-1] ^= 0xFF
	writeDSHTestLog(t, path, corrupt, true)
	w.scan(t.Context(), now)
	assertDSHState(t, table, "多帧", model.StateRunning, "")
	if err := os.Truncate(path, boundary+int64(len(last))); err != nil {
		t.Fatal(err)
	}
	w.scan(t.Context(), now)
	writeDSHTestLog(t, path, stop, true)
	w.scan(t.Context(), now)
	assertDSHState(t, table, "多帧", model.StateIdle, "")
}

func TestDSHZstdLineAcrossFrames(t *testing.T) {
	now := time.Now()
	w, table := testDSHWatcher(t, t.TempDir(), now)
	path := testDSHPath(w.dir, "跨帧", "session.v9.jsonl.zstd")
	encoder := testDSHEncoder(t)
	header := encoder.EncodeAll(dshTestLines(dshTestLine(1, now, "session", `,"id":"跨帧"`)), nil)
	writeDSHTestLog(t, path, header, false)
	w.scan(t.Context(), now)
	assertDSHState(t, table, "跨帧", model.StateIdle, "")
	line := dshTestLines(dshTestLine(2, now, "user/message", `,"data":{"text":"`+strings.Repeat("仅本地内容", 32<<10)+`"}`))
	cut := len(line) - 2
	writeDSHTestLog(t, path, encoder.EncodeAll(line[:cut], nil), true)
	w.scan(t.Context(), now)
	assertDSHState(t, table, "跨帧", model.StateIdle, "")
	if offset := w.logs[path].offset; offset != int64(len(header)) {
		t.Fatalf("跨帧半行提前提交了偏移 %d", offset)
	}
	writeDSHTestLog(t, path, encoder.EncodeAll(line[cut:], nil), true)
	w.scan(t.Context(), now)
	assertDSHState(t, table, "跨帧", model.StateRunning, "")
}

func TestDSHPlainLinesAndTruncation(t *testing.T) {
	now := time.Now()
	root := filepath.Join(t.TempDir(), "稍后创建")
	w, table := testDSHWatcher(t, root, now)
	w.scan(t.Context(), now)
	if len(w.logs) != 0 || len(table) != 0 {
		t.Fatal("目录未创建时出现会话")
	}
	path := testDSHPath(root, "明文", "session.v12.jsonl")
	header := dshTestLines(dshTestLine(0, now, "session", `,"cwd":"/项目/开发目录/"`))
	turn := dshTestLines(dshTestLine(1, now, "turn/start", ""))
	writeDSHTestLog(t, path, header, false)
	writeDSHTestLog(t, path, turn[:len(turn)-1], true)
	w.scan(t.Context(), now)
	if got := assertDSHState(t, table, "session-明文", model.StateIdle, ""); got.Project != "开发目录" || w.logs[path].offset != int64(len(header)) {
		t.Fatalf("明文会话元数据或偏移有误，得到 %+v，偏移 %d", got, w.logs[path].offset)
	}
	writeDSHTestLog(t, path, []byte("\n"), true)
	w.scan(t.Context(), now)
	assertDSHState(t, table, "session-明文", model.StateRunning, "")
	approval := dshTestLines(dshTestLine(2, now, "approval/asked", `,"data":{"id":"审批"}`))
	writeDSHTestLog(t, path, approval, true)
	w.scan(t.Context(), now)
	assertDSHState(t, table, "session-明文", model.StateWaitingInput, "等待工具授权")

	writeDSHTestLog(t, path, header, false)
	w.scan(t.Context(), now)
	assertDSHState(t, table, "session-明文", model.StateWaitingInput, "等待工具授权")
	if offset := w.logs[path].offset; offset != int64(len(header)) {
		t.Fatalf("截断后未从头读取，偏移 %d", offset)
	}
	decided := dshTestLines(dshTestLine(3, now, "approval/decided", `,"data":{"id":"审批"}`))
	writeDSHTestLog(t, path, bytes.Join([][]byte{turn, approval, decided, []byte("{坏行}\n")}, nil), true)
	w.scan(t.Context(), now)
	assertDSHState(t, table, "session-明文", model.StateRunning, "")
	if offset := w.logs[path].offset; offset != int64(len(header)+len(turn)+len(approval)+len(decided)) {
		t.Fatalf("非法尾行推进了偏移 %d", offset)
	}
}

func TestDSHRescansRewrittenZstd(t *testing.T) {
	now := time.Now()
	w, table := testDSHWatcher(t, t.TempDir(), now)
	path := testDSHPath(w.dir, "重写", "session.v4.jsonl.zstd")
	encoder := testDSHEncoder(t)
	header := dshTestLine(1, now, "session", `,"id":"重写"`)
	turn := dshTestLine(2, now, "turn/start", "")
	first := encoder.EncodeAll(dshTestLines(header, turn), nil)
	writeDSHTestLog(t, path, first, false)
	w.scan(t.Context(), now)
	assertDSHState(t, table, "重写", model.StateRunning, "")

	last := dshTestLine(3, now, "approval/asked", `,"data":{"toolName":"编译整个项目"}`)
	rewritten := encoder.EncodeAll(dshTestLines(header, turn, last), nil)
	if len(rewritten) <= len(first)+4 || bytes.Equal(rewritten[len(first):len(first)+4], first[:4]) {
		t.Fatal("测试重写未在原偏移处制造损坏")
	}
	writeDSHTestLog(t, path, rewritten, false)
	w.scan(t.Context(), now)
	assertDSHState(t, table, "重写", model.StateWaitingInput, "等待授权: 编译整个项目")
	if got := w.logs[path]; got.offset != int64(len(rewritten)) || len(got.session.seen) != 3 {
		t.Fatalf("重扫后的偏移或事件数有误，偏移 %d，事件数 %d", got.offset, len(got.session.seen))
	}
}

func TestDSHReplayFiltersSessions(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	w, table := testDSHWatcher(t, t.TempDir(), now)
	encoder := testDSHEncoder(t)
	for _, test := range []struct {
		id   string
		at   time.Time
		kind string
	}{
		{"近期空闲", now.Add(-time.Minute), "turn/end"},
		{"旧空闲", now.Add(-31 * time.Minute), "turn/end"},
		{"运行超时", now.Add(-11 * time.Minute), "turn/start"},
		{"过期运行", now.Add(-31 * time.Minute), "turn/start"},
		{"旧文件", now, "turn/start"},
	} {
		path := testDSHPath(w.dir, test.id, "session.v4.jsonl.zstd")
		lines := dshTestLines(
			dshTestLine(1, test.at, "session", fmt.Sprintf(`,"id":%q`, test.id)),
			dshTestLine(2, test.at, test.kind, ""),
		)
		writeDSHTestLog(t, path, encoder.EncodeAll(lines, nil), false)
		if test.id == "旧文件" {
			old := now.Add(-31 * time.Minute)
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	child := testDSHPath(w.dir, "子代理", "session.v4.jsonl.zstd")
	writeDSHTestLog(t, child, encoder.EncodeAll(dshTestLines(dshTestLine(1, now, "turn/start", "")), nil), false)
	w.scan(t.Context(), now)
	assertDSHState(t, table, "近期空闲", model.StateIdle, "")
	if got := assertDSHState(t, table, "运行超时", model.StateIdle, "运行超时"); got.UpdatedAt != now.Add(-11*time.Minute).Unix() {
		t.Fatalf("重放更新时间为 %d，期望事件时间", got.UpdatedAt)
	}
	if len(table) != 2 {
		t.Fatalf("历史或缺少会话元数据的文件进入了状态表，得到 %+v", table)
	}
	writeDSHTestLog(t, child, encoder.EncodeAll(dshTestLines(dshTestLine(2, now, "session", `,"id":"子代理","delegationDepth":1`)), nil), true)
	w.scan(t.Context(), now)
	if len(table) != 2 || !w.logs[child].session.ignored {
		t.Fatalf("子代理会话未过滤，得到 %+v", table)
	}
	oldFile := testDSHPath(w.dir, "旧文件", "session.v4.jsonl.zstd")
	if offset := w.logs[oldFile].offset; offset != 0 {
		t.Fatalf("首次扫描解压了修改时间过期的文件，偏移 %d", offset)
	}
	if err := os.Chtimes(oldFile, now, now); err != nil {
		t.Fatal(err)
	}
	w.scan(t.Context(), now)
	assertDSHState(t, table, "旧文件", model.StateRunning, "")
	if changed, _ := table.advance(now.Add(19 * time.Minute)); !changed {
		t.Fatal("旧运行会话未在最后事件 30 分钟后清理")
	}
	if _, ok := table[sessionKey{harness: DSH, id: "运行超时"}]; ok {
		t.Fatal("已过期的重放会话仍在状态表中")
	}
}

func TestDSHTitlePreservesTimedOutState(t *testing.T) {
	at := time.Now().Truncate(time.Second)
	table := make(sessionTable)
	entry := model.Agent{Harness: DSH, SessionID: "超时会话", State: model.StateRunning}
	table.applyDSH(dshUpdate{agent: entry, at: at, activityAt: at}, at)
	if changed, next := table.advance(at.Add(runningTimeout)); !changed || !next.Equal(at.Add(idleTimeout)) {
		t.Fatalf("运行超时后没有按最后事件安排清理，状态变化 %t，下次 %v", changed, next)
	}
	titleAt := at.Add(runningTimeout + time.Second)
	entry.Title = "超时后的标题"
	table.applyDSH(dshUpdate{agent: entry, at: titleAt}, titleAt)
	if got := assertDSHState(t, table, entry.SessionID, model.StateIdle, "运行超时"); got.Title != entry.Title || got.UpdatedAt != titleAt.Unix() {
		t.Fatalf("超时后更新标题有误，得到 %+v", got)
	}
}

func TestDSHEventTimestamps(t *testing.T) {
	for _, test := range []struct {
		input string
		want  time.Time
	}{
		{"1796700000123", time.Unix(1796700000, 123000000)},
		{"1796700000123.5", time.Unix(1796700000, 123500000)},
		{"1796700000", time.Unix(1796700000, 0)},
		{"1796700000.75", time.Unix(1796700000, 750000000)},
		{`"2026-12-08T14:00:00.123+08:00"`, time.Date(2026, 12, 8, 6, 0, 0, 123000000, time.UTC)},
		{"null", time.Time{}},
		{`"未知时间"`, time.Time{}},
	} {
		if got := dshEventTime(json.RawMessage(test.input)); !got.Equal(test.want) {
			t.Errorf("时间 %s 解析为 %v，期望 %v", test.input, got, test.want)
		}
	}
}

func TestDSHReplayKeepsNewerHook(t *testing.T) {
	now := time.Now()
	table := make(sessionTable)
	state := model.Agent{Harness: DSH, SessionID: "同一会话", State: model.StateIdle}
	event := Event{Harness: DSH, SessionID: state.SessionID, Name: userPromptSubmit, Detail: "实时事件"}
	table.apply(event, now)
	for _, at := range []time.Time{now.Add(-time.Second), now} {
		if table.applyDSH(dshUpdate{agent: state, at: at, activityAt: at}, now) {
			t.Fatal("磁盘重放覆盖了实时 Hook")
		}
		assertDSHState(t, table, state.SessionID, model.StateRunning, "实时事件")
	}
	state.Title = "更新的标题"
	later := now.Add(time.Second)
	table.applyDSH(dshUpdate{agent: state, at: later, activityAt: now.Add(-time.Second)}, later)
	if got := assertDSHState(t, table, state.SessionID, model.StateRunning, "实时事件"); got.Title != state.Title {
		t.Fatalf("较新的标题未更新，得到 %+v", got)
	}
	event.Name = sessionEnd
	table.apply(event, later)
	if table.applyDSH(dshUpdate{agent: state, at: later.Add(time.Second), activityAt: now}, later.Add(time.Second)) || table[sessionKey{harness: DSH, id: state.SessionID}].agent.State != "" {
		t.Fatal("磁盘重放恢复了 Hook 已结束的会话")
	}
	if at := later.Add(time.Millisecond); !table.applyDSH(dshUpdate{agent: state, at: at, activityAt: at}, at) {
		t.Fatal("更新的磁盘事件未进入状态表")
	}
}

func TestDSHSessionDirectoryConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DSH_HOME", "")
	if got := (Config{}).dshSessionsDir(); got != filepath.Join(home, ".dsh", "sessions") {
		t.Fatalf("默认会话目录有误，得到 %q", got)
	}
	dshHome := filepath.Join(home, "DeepSeek 目录")
	t.Setenv("DSH_HOME", dshHome)
	if got := (Config{}).dshSessionsDir(); got != filepath.Join(dshHome, "sessions") {
		t.Fatalf("DSH_HOME 会话目录有误，得到 %q", got)
	}
	for _, value := range []string{" Off ", "DISABLED", "\tNone\n"} {
		if got := (Config{DSHSessionsDir: value}).dshSessionsDir(); got != "" {
			t.Errorf("关闭值 %q 解析为 %q", value, got)
		}
	}
	path := filepath.Join(home, "config.json")
	if err := os.WriteFile(path, []byte(`{"dshSessionsDir":"配置目录"}`), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := loadConfig(path, true, Config{}, func(string) (string, bool) { return "", false })
	if err != nil || config.dshSessionsDir() != "配置目录" {
		t.Fatalf("读取 dshSessionsDir 得到 %+v，错误 %v", config, err)
	}
	override := filepath.Join(home, "自定义目录")
	t.Setenv("VIBE_DSH_SESSIONS_DIR", override)
	config, err = LoadConfig(path)
	if err != nil || config.dshSessionsDir() != override {
		t.Fatalf("环境变量未覆盖配置目录，得到 %+v，错误 %v", config, err)
	}
}

func TestDaemonDSHReports(t *testing.T) {
	const prompt = "仅本地提示正文"
	const argument = "仅本地工具参数"
	const credential = "fixture-credential"
	assertPrivate := func(data []byte) {
		for _, value := range []string{prompt, argument, credential} {
			if bytes.Contains(data, []byte(value)) {
				t.Error("上报或日志包含本地数据")
			}
		}
	}
	reports := make(chan model.Report, 16)
	base, remote := startTestHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/api/v1/devices/dsh-test/report" || r.Header.Get("Authorization") != "Bearer dsh-test" {
			t.Error("dsh 上报路径、方法或鉴权有误")
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("读取上报失败：%v", err)
		}
		assertPrivate(data)
		var report model.Report
		if err := json.Unmarshal(data, &report); err != nil {
			t.Errorf("解析上报失败：%v", err)
		}
		w.WriteHeader(http.StatusOK)
		select {
		case reports <- report:
		default:
			t.Error("测试收到过多上报")
		}
	}))
	dir := filepath.Join(t.TempDir(), "sessions")
	var logs bytes.Buffer
	d, err := newDaemon(Config{RelayURL: base, Token: "dsh-test", DeviceID: "dsh-test", DSHSessionsDir: dir}, log.New(&logs, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	pipe, localHTTP := testhttp.Pipe()
	local := &localClient{Client: localHTTP, baseURL: "http://vibe-agent"}
	defer local.CloseIdleConnections()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- d.serve(ctx, &localListener{Listener: pipe}, remote) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("代理退出失败：%v", err)
			}
			assertPrivate(logs.Bytes())
		case <-time.After(3 * time.Second):
			t.Error("取消后代理未及时退出")
		}
	}()
	awaitReport := func(want model.Counts, state model.State) []model.Agent {
		t.Helper()
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		for {
			select {
			case report := <-reports:
				counts, agents := model.SummarizeAgents(report.Agents)
				if counts == want && counts.OnlineState() == state {
					return agents
				}
			case <-deadline.C:
				t.Fatalf("未收到计数为 %+v 的 %s 上报", want, state)
			}
		}
	}
	hook := func(harness, event, payload string) {
		t.Helper()
		var output bytes.Buffer
		runHook(ctx, HookOptions{Harness: harness, Event: event}, strings.NewReader(payload), &output, func(ctx context.Context, event Event) {
			sendHook(ctx, local, event)
		})
		if output.Len() != 0 {
			t.Fatalf("%s Hook 向宿主输出了内容", harness)
		}
	}
	awaitReport(model.Counts{}, model.StateIdle)
	hook(Codex, userPromptSubmit, `{"session_id":"共享标识"}`)
	awaitReport(model.Counts{Running: 1}, model.StateRunning)

	path := testDSHPath(dir, "桌面会话", "session.v4.jsonl.zstd")
	encoder := testDSHEncoder(t)
	appendFrame := func(lines ...string) {
		t.Helper()
		writeDSHTestLog(t, path, encoder.EncodeAll(dshTestLines(lines...), nil), true)
	}
	now := time.Now().Truncate(time.Millisecond)
	appendFrame(
		dshTestLine(1, now, "session", `,"id":"共享标识","cwd":"/代码/中文项目"`),
		dshTestLine(2, now, "session/title", `,"data":{"title":"中文标题 token=`+credential+`"}`),
		dshTestLine(3, now, "user/message", `,"data":{"text":"`+prompt+`","title":"`+prompt+`"},"detail":"`+prompt+`"`),
		dshTestLine(4, now, "tool/call", `,"data":{"name":"Bash","arguments":{"text":"`+argument+`"}}`),
	)
	var got model.Agent
	for _, item := range awaitReport(model.Counts{Running: 2}, model.StateRunning) {
		if item.Harness == DSH {
			got = item
		}
	}
	if got.SessionID != "共享标识" || got.Project != "中文项目" || got.Title != "中文标题 token=[已脱敏]" || got.Detail != "工具 Bash" || got.UpdatedAt != now.Unix() {
		t.Fatalf("dsh 云端会话元数据有误，得到 %+v", got)
	}
	appendFrame(dshTestLine(5, time.Now(), "approval/asked", `,"data":{"id":"批准","toolName":"Bash","reason":"`+argument+`"}`))
	agents := awaitReport(model.Counts{Waiting: 1, Running: 1}, model.StateWaitingInput)
	if agents[0].Harness != DSH || agents[0].Detail != "等待授权: Bash" {
		t.Fatalf("等待授权的 dsh 会话有误，得到 %+v", agents)
	}
	status, err := queryStatus(ctx, local)
	var output bytes.Buffer
	if err != nil || status.State != model.StateWaitingInput || WriteStatusTable(&output, status) != nil ||
		!strings.Contains(output.String(), "dsh") || !strings.Contains(output.String(), "中文项目") {
		t.Fatalf("本机 dsh 状态有误，得到 %+v，错误 %v", status, err)
	}
	assertPrivate(output.Bytes())
	appendFrame(dshTestLine(6, time.Now(), "approval/decided", `,"data":{"id":"批准"}`), dshTestLine(7, time.Now(), "turn/end", ""))
	awaitReport(model.Counts{Running: 1, Idle: 1}, model.StateRunning)
	hook(DSH, postToolUseFailure, `{"session_id":"共享标识","tool_name":"Bash","tool_input":{"text":"`+argument+`"},"prompt":"`+prompt+`"}`)
	for _, item := range awaitReport(model.Counts{Running: 2}, model.StateRunning) {
		if item.Harness == DSH && item.Detail != "工具 Bash 执行失败" {
			t.Fatalf("dsh Hook 状态有误，得到 %+v", item)
		}
	}
	hook(Codex, stop, `{"session_id":"共享标识"}`)
	awaitReport(model.Counts{Running: 1, Idle: 1}, model.StateRunning)
	hook(DSH, stop, `{"session_id":"共享标识"}`)
	awaitReport(model.Counts{Idle: 2}, model.StateIdle)
}

func testDSHWatcher(t *testing.T, dir string, now time.Time) (*dshWatcher, sessionTable) {
	t.Helper()
	table := make(sessionTable)
	w := &dshWatcher{dir: dir, publish: func(update dshUpdate) { table.applyDSH(update, now) }}
	t.Cleanup(w.close)
	return w, table
}

func testDSHEncoder(t *testing.T) *zstd.Encoder {
	t.Helper()
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithEncoderCRC(true))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = encoder.Close() })
	return encoder
}

func testDSHPath(dir, id, name string) string {
	return filepath.Join(dir, "项目", "session-"+id, name)
}

func dshTestLine(seq int, at time.Time, kind, fields string) string {
	return fmt.Sprintf(`{"type":%q,"seq":%d,"time":%d%s}`, kind, seq, at.UnixMilli(), fields)
}

func dshTestLines(lines ...string) []byte {
	return []byte(strings.Join(lines, "\n") + "\n")
}

func writeDSHTestLog(t *testing.T, path string, data []byte, appendData bool) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	mode := os.O_TRUNC
	if appendData {
		mode = os.O_APPEND
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|mode, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.Write(data)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("写入测试会话失败：%v，关闭错误 %v", err, closeErr)
	}
}

func assertDSHState(t *testing.T, table sessionTable, id string, state model.State, detail string) model.Agent {
	t.Helper()
	got := table[sessionKey{harness: DSH, id: id}].agent
	if got.Harness != DSH || got.SessionID != id || got.State != state || got.Detail != detail {
		t.Fatalf("dsh 会话 %s 为 %+v，期望状态 %s，详情 %q", id, got, state, detail)
	}
	return got
}
