package agent

import (
	"strings"
	"testing"
	"time"

	"home-hub-cloud/agent/internal/model"
)

func TestSessionTitleUpdates(t *testing.T) {
	for _, harness := range []string{Claude, Codex} {
		t.Run(harness, func(t *testing.T) {
			now := time.Unix(1796700000, 0)
			table := make(sessionTable)
			key := sessionKey{harness: harness, id: "s"}
			for _, test := range []struct{ name, input, want string }{
				{sessionStart, `{"session_id":"s"}`, ""},
				{userPromptSubmit, `{"session_id":"s","prompt":"## 调研红绿灯\n补充说明"}`, "调研红绿灯"},
				{userPromptSubmit, `{"session_id":"s","prompt":"继续"}`, "调研红绿灯"},
				{preToolUse, `{"session_id":"s","session_title":"实现红绿灯"}`, "实现红绿灯"},
				{userPromptSubmit, `{"session_id":"s","prompt":"好的"}`, "实现红绿灯"},
				{stop, `{"session_id":"s","title":"红绿灯验收"}`, "红绿灯验收"},
			} {
				event := readHook(HookOptions{Harness: harness, Event: test.name}, strings.NewReader(test.input))
				table.apply(event, now)
				if got := table[key].agent.Title; got != test.want {
					t.Fatalf("%s 后标题为 %q，期望 %q", test.name, got, test.want)
				}
				now = now.Add(time.Second)
			}
		})
	}
}

func TestPermissionDebounce(t *testing.T) {
	now := time.Unix(1796700000, 0)
	table := make(sessionTable)
	key := sessionKey{harness: Codex, id: "same"}
	codex := Event{Harness: Codex, SessionID: "same", Name: userPromptSubmit, Project: "终端灯", Title: "红绿灯调研"}
	if !table.apply(codex, now) || table[key].agent.State != model.StateRunning {
		t.Fatal("提交提示后未进入运行状态")
	}
	other := Event{Harness: Antigravity, SessionID: "same", Name: preToolUse, ToolName: askQuestion}
	if !table.apply(other, now) || table[sessionKey{harness: Antigravity, id: "same"}].agent.State != model.StateWaitingInput {
		t.Fatal("不同 Harness 的同名会话未独立维护")
	}
	codex.Name = permissionRequest
	codex.Detail = "需要审批"
	if table.apply(codex, now) {
		t.Fatal("收到授权事件时立即切换了状态")
	}
	if changed, next := table.advance(now.Add(permissionDelay - time.Millisecond)); changed || next != now.Add(permissionDelay) {
		t.Fatalf("防抖期限有误，改变 %t，下次 %v", changed, next)
	}
	if changed, _ := table.advance(now.Add(permissionDelay)); !changed {
		t.Fatal("防抖期限到达后未切换状态")
	}
	if got := table[key].agent; got.State != model.StateWaitingInput || got.Project != "终端灯" || got.Title != "红绿灯调研" || got.Detail != "需要审批" {
		t.Fatalf("等待状态会话内容有误，得到 %+v", got)
	}
}

func TestCancelPermission(t *testing.T) {
	for _, harness := range []string{Codex, Claude} {
		events := []string{preToolUse, postToolUse, stop, sessionEnd, userPromptSubmit}
		if harness == Claude {
			events = append(events, postToolUseFailure)
		}
		for _, name := range events {
			t.Run(harness+"/"+name, func(t *testing.T) {
				now := time.Unix(1796700000, 0)
				table := make(sessionTable)
				begin := Event{Harness: harness, SessionID: "same", Name: sessionStart, Title: "会话标题"}
				key := sessionKey{harness: harness, id: "same"}
				table.apply(begin, now)
				table.apply(Event{Harness: harness, SessionID: "same", Name: permissionRequest}, now)
				table.apply(Event{Harness: harness, SessionID: "same", Name: name}, now.Add(500*time.Millisecond))
				if changed, _ := table.advance(now.Add(permissionDelay)); changed {
					t.Fatal("已取消的授权请求触发了黄灯")
				}
				entry, found := table[key]
				switch name {
				case sessionEnd:
					if found {
						t.Fatal("结束的会话仍存在")
					}
				case stop:
					if entry.agent.State != model.StateIdle || entry.agent.Title != begin.Title {
						t.Fatalf("停止后的会话有误，得到 %+v", entry.agent)
					}
				default:
					if entry.agent.State != model.StateRunning {
						t.Fatalf("事件 %s 后未恢复运行，得到 %+v", name, entry.agent)
					}
				}
			})
		}
	}
}

func TestClaudeSessionEvents(t *testing.T) {
	now := time.Unix(1796700000, 0)
	table := make(sessionTable)
	key := sessionKey{harness: Claude, id: "s"}
	apply := func(name string, at time.Time) bool {
		t.Helper()
		event := Event{Harness: key.harness, SessionID: key.id, Name: name}
		if !event.supported() {
			t.Fatalf("Claude 不支持事件 %s", name)
		}
		return table.apply(event, at)
	}
	for _, test := range []struct {
		name string
		want model.State
	}{
		{sessionStart, model.StateIdle},
		{userPromptSubmit, model.StateRunning},
		{preToolUse, model.StateRunning},
	} {
		apply(test.name, now)
		if got := table[key].agent.State; got != test.want {
			t.Fatalf("%s 后状态为 %s，期望 %s", test.name, got, test.want)
		}
	}
	if apply(permissionRequest, now) || table[key].agent.State != model.StateRunning {
		t.Fatal("授权事件立即改变了运行状态")
	}
	due := now.Add(1500 * time.Millisecond)
	if changed, next := table.advance(due.Add(-time.Millisecond)); changed || next != due {
		t.Fatalf("防抖提前触发或期限有误，改变 %t，下次 %v", changed, next)
	}
	if changed, _ := table.advance(due); !changed || table[key].agent.State != model.StateWaitingInput || table[key].agent.Detail != "等待工具授权" {
		t.Fatalf("防抖到期后的会话有误，得到 %+v", table[key])
	}
	apply(postToolUse, due.Add(time.Second))
	if got := table[key].agent.State; got != model.StateRunning {
		t.Fatalf("工具完成后状态为 %s", got)
	}
	apply(postToolUseFailure, due.Add(2*time.Second))
	if got := table[key].agent; got.State != model.StateRunning || got.Detail != "工具执行失败" {
		t.Fatalf("工具失败后的会话有误，得到 %+v", got)
	}
	apply(stop, due.Add(3*time.Second))
	if got := table[key].agent.State; got != model.StateIdle {
		t.Fatalf("停止后状态为 %s", got)
	}
	if !apply(sessionEnd, due.Add(4*time.Second)) || len(table) != 0 {
		t.Fatalf("会话结束后仍有会话，得到 %+v", table)
	}
	if (Event{Harness: Codex, Name: postToolUseFailure}).supported() || (Event{Harness: Claude, Name: preInvocation}).supported() {
		t.Fatal("接受了来源不支持的事件")
	}
}

func TestClaudeWaitingInput(t *testing.T) {
	now := time.Unix(1796700000, 0)
	table := make(sessionTable)
	key := sessionKey{harness: Claude, id: "s"}
	for _, test := range []struct {
		event  Event
		state  model.State
		detail string
	}{
		{Event{Name: preToolUse, ToolName: askUserQuestion}, model.StateWaitingInput, "等待用户回答"},
		{Event{Name: preToolUse, ToolName: "Bash"}, model.StateRunning, "工具 Bash"},
		{Event{Name: permissionRequest}, model.StateRunning, "工具 Bash"},
		{Event{Name: notification, NotificationType: "elicitation_dialog"}, model.StateWaitingInput, "等待用户输入"},
		{Event{Name: postToolUse}, model.StateRunning, ""},
		{Event{Name: notification, NotificationType: "agent_needs_input", Detail: "请确认"}, model.StateWaitingInput, "请确认"},
		{Event{Name: postToolUseFailure}, model.StateRunning, "工具执行失败"},
	} {
		event := test.event
		event.Harness, event.SessionID = key.harness, key.id
		if !event.supported() {
			t.Fatalf("未接受事件 %+v", event)
		}
		table.apply(event, now)
		if got := table[key].agent; got.State != test.state || got.Detail != test.detail {
			t.Errorf("%s 后状态或详情有误：%+v", event.Name, got)
		}
		if event.Name == notification && !table[key].permissionAt.IsZero() {
			t.Error("交互通知未取消待处理的授权防抖")
		}
		now = now.Add(time.Second)
	}
}

func TestClaudeToolFailureDetail(t *testing.T) {
	for _, test := range []struct{ tool, detail, want string }{
		{"Bash", "", "工具 Bash 执行失败"},
		{"", "", "工具执行失败"},
		{"Bash", "命令退出码 1", "命令退出码 1"},
		{strings.Repeat("工", model.MaxDetail), "", "工具 " + strings.Repeat("工", model.MaxDetail-8) + " 执行失败"},
	} {
		event := Event{Harness: Claude, SessionID: "s", Name: postToolUseFailure, ToolName: test.tool, Detail: test.detail}
		table := make(sessionTable)
		table.apply(event, time.Unix(1796700000, 0))
		if got := table[sessionKey{harness: Claude, id: "s"}].agent; got.State != model.StateRunning || got.Detail != test.want {
			t.Errorf("工具失败后的会话为 %+v，期望详情 %q", got, test.want)
		}
	}
}

func TestAntigravityInvocationKeepsRunning(t *testing.T) {
	now := time.Unix(1796700000, 0)
	key := sessionKey{harness: Antigravity, id: "多步会话"}
	table := make(sessionTable)
	for _, name := range []string{preInvocation, postToolUse, postInvocation} {
		if name == postInvocation {
			// 预置尚未到期的防抖，验证模型调用结束时会清除它。
			entry := table[key]
			entry.permissionAt = now.Add(permissionDelay)
			table[key] = entry
		}
		table.apply(Event{Harness: key.harness, SessionID: key.id, Name: name}, now)
		entry := table[key]
		if entry.agent.State != model.StateRunning || !entry.permissionAt.IsZero() {
			t.Fatalf("%s 之后状态为 %s，防抖期限为 %v", name, entry.agent.State, entry.permissionAt)
		}
		now = now.Add(time.Second)
	}
}

func TestAntigravityStop(t *testing.T) {
	busy, idle := false, true
	for _, test := range []struct {
		name       string
		fullyIdle  *bool
		detail     string
		wantState  model.State
		wantDetail string
	}{
		{"后台任务", &busy, "", model.StateRunning, "后台任务运行中"},
		{"自定义详情", &busy, "正在编译", model.StateRunning, "正在编译"},
		{"完全空闲", &idle, "", model.StateIdle, ""},
		{"字段缺省", nil, "", model.StateIdle, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			now := time.Unix(1796700000, 0)
			key := sessionKey{harness: Antigravity, id: "会话"}
			table := make(sessionTable)
			table.apply(Event{Harness: key.harness, SessionID: key.id, Name: preInvocation}, now)
			table.apply(Event{
				Harness: key.harness, SessionID: key.id, Name: stop,
				FullyIdle: test.fullyIdle, Detail: test.detail,
			}, now.Add(time.Second))
			if got := table[key].agent; got.State != test.wantState || got.Detail != test.wantDetail {
				t.Fatalf("Stop 后状态为 %s，详情为 %q，期望 %s 和 %q", got.State, got.Detail, test.wantState, test.wantDetail)
			}
		})
	}
}

func TestSessionTimeouts(t *testing.T) {
	start := time.Unix(1796700000, 0)
	table := make(sessionTable)
	key := sessionKey{harness: Codex, id: "a"}
	event := Event{Harness: Codex, SessionID: "a", Name: preToolUse}
	table.apply(event, start)
	lastEvent := start.Add(time.Minute)
	table.apply(event, lastEvent)
	if changed, next := table.advance(start.Add(runningTimeout)); changed || next != lastEvent.Add(runningTimeout) {
		t.Fatalf("最近事件未续期，改变 %t，下次 %v", changed, next)
	}
	idleAt := lastEvent.Add(runningTimeout)
	if changed, next := table.advance(idleAt); !changed || table[key].agent.State != model.StateIdle || next != idleAt.Add(idleTimeout) {
		t.Fatalf("运行超时未回落，改变 %t，下次 %v，状态 %+v", changed, next, table[key])
	}
	if changed, _ := table.advance(idleAt.Add(idleTimeout - time.Second)); changed {
		t.Fatal("空闲会话被提前清理")
	}
	if changed, next := table.advance(idleAt.Add(idleTimeout)); !changed || len(table) != 0 || !next.IsZero() {
		t.Fatal("空闲超时未清理会话")
	}
}
