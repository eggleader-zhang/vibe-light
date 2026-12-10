package agent

import (
	"time"
	"unicode/utf8"

	"home-hub-cloud/internal/model"
)

const (
	permissionDelay = 1500 * time.Millisecond
	runningTimeout  = 10 * time.Minute
	idleTimeout     = 30 * time.Minute
)

type sessionKey struct {
	harness string
	id      string
}

type session struct {
	agent        model.Agent
	lastEvent    time.Time
	permission   Event
	permissionAt time.Time
}

type sessionTable map[sessionKey]session

func (table sessionTable) apply(event Event, now time.Time) bool {
	key := sessionKey{harness: event.Harness, id: event.SessionID}
	entry := table[key]
	previous := entry.agent
	if event.Name == sessionEnd {
		delete(table, key)
		return previous.State != ""
	}
	entry.lastEvent = now
	if event.Name == permissionRequest {
		entry.permission = event
		entry.permissionAt = now.Add(permissionDelay)
		table[key] = entry
		return false
	}
	entry.permission = Event{}
	entry.permissionAt = time.Time{}
	state := model.StateRunning
	switch event.Name {
	case sessionStart:
		state = model.StateIdle
	case stop:
		if event.Harness == Antigravity && event.FullyIdle != nil && !*event.FullyIdle {
			event.Detail = firstText(event.Detail, "后台任务运行中")
		} else {
			state = model.StateIdle
		}
	case preToolUse:
		if event.Harness == Antigravity {
			state = model.StateWaitingInput
		}
	}
	entry.agent = updateAgent(previous, event, state, now)
	table[key] = entry
	return entry.agent != previous
}

func (entry session) deadline() time.Time {
	if !entry.permissionAt.IsZero() {
		return entry.permissionAt
	}
	switch entry.agent.State {
	case model.StateRunning:
		return entry.lastEvent.Add(runningTimeout)
	case model.StateIdle:
		return entry.lastEvent.Add(idleTimeout)
	}
	return time.Time{}
}

// advance 处理到期会话，并为整个状态表找出下一次需要唤醒的时刻。
func (table sessionTable) advance(now time.Time) (bool, time.Time) {
	var next time.Time
	changed := false
	for key, entry := range table {
		deadline := entry.deadline()
		if !deadline.IsZero() && !now.Before(deadline) {
			changed = true
			switch {
			case !entry.permissionAt.IsZero():
				entry.agent = updateAgent(entry.agent, entry.permission, model.StateWaitingInput, now)
				entry.permission = Event{}
				entry.permissionAt = time.Time{}
			case entry.agent.State == model.StateRunning:
				entry.agent.State = model.StateIdle
				entry.agent.Detail = "运行超时"
				entry.agent.UpdatedAt = now.Unix()
			default:
				delete(table, key)
				continue
			}
			entry.lastEvent = now
			table[key] = entry
			deadline = entry.deadline()
		}
		if !deadline.IsZero() && (next.IsZero() || deadline.Before(next)) {
			next = deadline
		}
	}
	return changed, next
}

func updateAgent(current model.Agent, event Event, state model.State, now time.Time) model.Agent {
	current.SessionID = event.SessionID
	current.Harness = event.Harness
	current.Project = firstText(event.Project, current.Project)
	current.Title = firstText(event.Title, current.Title)
	current.State = state
	current.Detail = event.Detail
	current.UpdatedAt = now.Unix()
	if current.Detail == "" {
		switch {
		case event.Name == permissionRequest:
			current.Detail = "等待工具授权"
		case event.Name == postToolUseFailure:
			current.Detail = "工具执行失败"
			if event.ToolName != "" {
				const prefix, suffix = "工具 ", " 执行失败"
				name := model.CleanText(event.ToolName, model.MaxDetail-utf8.RuneCountInString(prefix+suffix))
				current.Detail = prefix + name + suffix
			}
		case state == model.StateWaitingInput:
			current.Detail = "等待用户回答"
		case event.ToolName != "":
			current.Detail = model.CleanText("工具 "+event.ToolName, model.MaxDetail)
		}
	}
	return current
}
