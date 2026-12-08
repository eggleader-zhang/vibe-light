package relay

import (
	"sync"
	"time"

	"home-hub-cloud/internal/model"
)

type deviceRecord struct {
	summary  model.DeviceSummary
	agents   []agentStatus
	lastSeen time.Time
}

type agentStatus struct {
	model.Agent
	StateSince int64 `json:"stateSince"`
}

type deviceWithAgents struct {
	ServerTime int64 `json:"serverTime"`
	model.DeviceSummary
	Agents []agentStatus `json:"agents"`
}

type DeviceDetails struct {
	ServerTime int64              `json:"serverTime"`
	Devices    []deviceWithAgents `json:"devices"`
}

type store struct {
	mu          sync.RWMutex
	devices     map[string]deviceRecord
	subscribers map[string]map[chan struct{}]struct{}
}

func newStore() *store {
	return &store{
		devices:     make(map[string]deviceRecord),
		subscribers: make(map[string]map[chan struct{}]struct{}),
	}
}

func (s *store) report(id string, report model.Report) int64 {
	counts, agents := model.CollectAgents(report.Agents)
	name := model.CleanText(report.DeviceName, model.MaxDeviceName)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.devices[id] = deviceRecord{
		summary: model.DeviceSummary{
			DeviceID: id, DeviceName: name, Online: true,
			State: counts.OnlineState(), Counts: counts, UpdatedAt: now.Unix(),
		},
		agents: trackAgentStates(s.devices[id].agents, agents, now.Unix()), lastSeen: now,
	}
	s.notifyLocked("")
	s.notifyLocked(id)
	return now.Unix()
}

func trackAgentStates(previous []agentStatus, agents []model.Agent, now int64) []agentStatus {
	states := make(map[[2]string]agentStatus, len(previous))
	for _, agent := range previous {
		states[[2]string{agent.Harness, agent.SessionID}] = agent
	}
	result := make([]agentStatus, 0, len(agents))
	for _, agent := range agents {
		since := now
		if agent.UpdatedAt > 0 {
			since = min(agent.UpdatedAt, now)
		}
		if prior, ok := states[[2]string{agent.Harness, agent.SessionID}]; ok {
			if prior.State == agent.State {
				since = prior.StateSince
			} else {
				since = max(prior.StateSince, since)
			}
		}
		result = append(result, agentStatus{Agent: agent, StateSince: since})
	}
	return result
}

func (s *store) expire(now time.Time, ttl time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for id, device := range s.devices {
		if !device.summary.Online || now.Sub(device.lastSeen) <= ttl {
			continue
		}
		device.summary = device.summary.Offline()
		device.agents = []agentStatus{}
		s.devices[id] = device
		s.notifyLocked(id)
		changed = true
	}
	if changed {
		s.notifyLocked("")
	}
}

func (s *store) list() model.ListSnapshot {
	s.mu.RLock()
	devices := make([]model.DeviceSummary, 0, len(s.devices))
	for _, device := range s.devices {
		devices = append(devices, device.summary)
	}
	s.mu.RUnlock()
	return model.ListSnapshot{ServerTime: time.Now().Unix(), Devices: model.SortDevices(devices)}
}

func (s *store) detail(id string) (model.DeviceSnapshot, bool) {
	s.mu.RLock()
	device, found := s.devices[id]
	s.mu.RUnlock()
	if !found {
		device.summary = model.DeviceSummary{DeviceID: id}.Offline()
	}
	visible := device.agents[:min(len(device.agents), model.MaxAgents)]
	agents := make([]model.Agent, 0, len(visible))
	for _, agent := range visible {
		agents = append(agents, agent.Agent)
	}
	return model.DeviceSnapshot{
		ServerTime: time.Now().Unix(), DeviceSummary: device.summary, Agents: agents,
	}, found
}

// 空标识订阅整机列表。每个订阅者只需记住有新数据，读取时再获取当前快照。
func (s *store) subscribe(id string) (<-chan struct{}, func()) {
	updates := make(chan struct{}, 1)
	s.mu.Lock()
	if s.subscribers[id] == nil {
		s.subscribers[id] = make(map[chan struct{}]struct{})
	}
	s.subscribers[id][updates] = struct{}{}
	s.mu.Unlock()

	return updates, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subscribers[id], updates)
		if len(s.subscribers[id]) == 0 {
			delete(s.subscribers, id)
		}
	}
}

func (s *store) notifyLocked(id string) {
	for updates := range s.subscribers[id] {
		select {
		case updates <- struct{}{}:
		default:
		}
	}
}

func (s *store) details() DeviceDetails {
	s.mu.RLock()
	defer s.mu.RUnlock()
	summaries := make([]model.DeviceSummary, 0, len(s.devices))
	for _, device := range s.devices {
		summaries = append(summaries, device.summary)
	}
	now := time.Now().Unix()
	result := make([]deviceWithAgents, 0, len(summaries))
	for _, summary := range model.SortAllDevices(summaries) {
		result = append(result, deviceWithAgents{
			ServerTime: now, DeviceSummary: summary, Agents: s.devices[summary.DeviceID].agents,
		})
	}
	return DeviceDetails{ServerTime: now, Devices: result}
}
