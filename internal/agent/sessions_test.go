package agent

import (
	"testing"
	"time"

	"home-hub-cloud/internal/model"
)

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
	for _, name := range []string{preToolUse, postToolUse, stop, sessionEnd, userPromptSubmit} {
		t.Run(name, func(t *testing.T) {
			now := time.Unix(1796700000, 0)
			table := make(sessionTable)
			begin := Event{Harness: Codex, SessionID: "same", Name: sessionStart, Title: "会话标题"}
			key := sessionKey{harness: Codex, id: "same"}
			table.apply(begin, now)
			table.apply(Event{Harness: Codex, SessionID: "same", Name: permissionRequest}, now)
			table.apply(Event{Harness: Codex, SessionID: "same", Name: name}, now.Add(500*time.Millisecond))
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
