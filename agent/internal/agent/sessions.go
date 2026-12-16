package agent

import (
	"time"
	"unicode/utf8"

	"home-hub-cloud/agent/internal/model"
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
	fromDSHLog   bool
}

type sessionTable map[sessionKey]session

func (table sessionTable) apply(event Event, now time.Time) bool {
	key := sessionKey{harness: event.Harness, id: event.SessionID}
	entry := table[key]
	previous := entry.agent
	if event.Name == sessionEnd {
		if event.Harness == DSH {
			// 保留 Hook 结束时间，防止较旧的磁盘重放重新显示会话。
			table[key] = session{lastEvent: now}
		} else {
			delete(table, key)
		}
		return previous.State != ""
	}
	entry.lastEvent = now
	entry.fromDSHLog = false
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
		if event.Harness == Antigravity || event.Harness == Claude && event.ToolName == askUserQuestion {
			state = model.StateWaitingInput
		}
	case notification:
		state = model.StateWaitingInput
	}
	entry.agent = updateAgent(previous, event, state, now)
	table[key] = entry
	return entry.agent != previous
}

func (table sessionTable) applyDSH(update dshUpdate, now time.Time) bool {
	agent, at := update.agent, update.at
	key := sessionKey{harness: DSH, id: agent.SessionID}
	previous := table[key]
	if at.Before(previous.lastEvent) || at.Equal(previous.lastEvent) && !previous.fromDSHLog {
		return false
	}
	if !previous.fromDSHLog && !previous.lastEvent.IsZero() && !update.activityAt.After(previous.lastEvent) {
		if previous.agent.State == "" {
			return false
		}
		// 较新的标题等元数据可以更新，Hook 的状态和授权防抖继续生效。
		entry := previous
		entry.agent.Project = firstText(agent.Project, entry.agent.Project)
		entry.agent.Title = firstText(agent.Title, entry.agent.Title)
		entry.agent.UpdatedAt = max(at.Unix(), entry.agent.UpdatedAt)
		table[key] = entry
		return entry.agent != previous.agent
	}
	if previous.fromDSHLog && update.activityAt.IsZero() {
		agent.State, agent.Detail = previous.agent.State, previous.agent.Detail
	}
	agent.UpdatedAt = at.Unix()
	entry := session{agent: agent, lastEvent: at, fromDSHLog: true}
	if deadline := entry.deadline(); !deadline.IsZero() && !now.Before(deadline) && entry.expire(now) {
		delete(table, key)
		return previous.agent.State != ""
	}
	table[key] = entry
	return entry.agent != previous.agent
}

func (entry session) deadline() time.Time {
	if !entry.permissionAt.IsZero() {
		return entry.permissionAt
	}
	switch entry.agent.State {
	case model.StateRunning:
		return entry.lastEvent.Add(runningTimeout)
	case model.StateIdle, "":
		return entry.lastEvent.Add(idleTimeout)
	}
	return time.Time{}
}

// expire 处理已到期的会话，返回是否应从状态表移除。
func (entry *session) expire(now time.Time) bool {
	switch {
	case !entry.permissionAt.IsZero():
		entry.agent = updateAgent(entry.agent, entry.permission, model.StateWaitingInput, now)
		entry.permission = Event{}
		entry.permissionAt = time.Time{}
	case entry.agent.State == model.StateRunning:
		entry.agent.State = model.StateIdle
		entry.agent.Detail = "运行超时"
		if entry.fromDSHLog {
			return !now.Before(entry.deadline())
		}
		entry.agent.UpdatedAt = now.Unix()
	default:
		return true
	}
	entry.lastEvent = now
	return false
}

// advance 处理到期会话，并为整个状态表找出下一次需要唤醒的时刻。
func (table sessionTable) advance(now time.Time) (bool, time.Time) {
	var next time.Time
	changed := false
	for key, entry := range table {
		deadline := entry.deadline()
		if !deadline.IsZero() && !now.Before(deadline) {
			visible := entry.agent.State != ""
			if entry.expire(now) {
				changed = changed || visible
				delete(table, key)
				continue
			}
			changed = true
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
	if event.Title != "" {
		current.Title = event.Title
	} else if current.Title == "" && event.FallbackTitle != "" {
		current.Title = event.FallbackTitle
	}
	current.State = state
	current.Detail = event.Detail
	current.UpdatedAt = now.Unix()
	if current.Detail == "" {
		switch {
		case event.Name == permissionRequest:
			current.Detail = "等待工具授权"
		case event.Name == notification:
			current.Detail = "等待用户输入"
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
