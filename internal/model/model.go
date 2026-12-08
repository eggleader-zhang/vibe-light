package model

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
)

type State string

const (
	StateRunning      State = "running"
	StateWaitingInput State = "waiting_input"
	StateIdle         State = "idle"
	StateOffline      State = "offline"
)

const (
	MaxAgents      = 12
	MaxDevices     = 16
	MaxReportBytes = 1 << 20

	MaxDeviceName = 80
	MaxSessionID  = 128
	MaxHarness    = 32
	MaxProject    = 120
	MaxTitle      = 160
	MaxDetail     = 240
)

type Counts struct {
	Waiting int `json:"waiting"`
	Running int `json:"running"`
	Idle    int `json:"idle"`
}

func (c Counts) OnlineState() State {
	if c.Waiting > 0 {
		return StateWaitingInput
	}
	if c.Running > 0 {
		return StateRunning
	}
	return StateIdle
}

type Agent struct {
	SessionID string `json:"sessionId"`
	Harness   string `json:"harness"`
	Project   string `json:"project"`
	Title     string `json:"title"`
	State     State  `json:"state"`
	Detail    string `json:"detail"`
	UpdatedAt int64  `json:"updatedAt"`
}

type Report struct {
	DeviceName string  `json:"deviceName"`
	Agents     []Agent `json:"agents"`
}

type DeviceSummary struct {
	DeviceID   string `json:"deviceId"`
	DeviceName string `json:"deviceName"`
	Online     bool   `json:"online"`
	State      State  `json:"state"`
	Counts     Counts `json:"counts"`
	UpdatedAt  int64  `json:"updatedAt"`
}

type DeviceSnapshot struct {
	ServerTime int64 `json:"serverTime"`
	DeviceSummary
	Agents []Agent `json:"agents"`
}

type ListSnapshot struct {
	ServerTime int64           `json:"serverTime"`
	Devices    []DeviceSummary `json:"devices"`
}

func (d DeviceSummary) Offline() DeviceSummary {
	d.Online = false
	d.State = StateOffline
	d.Counts = Counts{}
	return d
}

// ValidDeviceID 校验可独立用作 URL 路径段的设备标识。
func ValidDeviceID(id string) bool {
	return id != "" && id != "." && id != ".." &&
		!strings.ContainsAny(id, "/\\") && CleanText(id, 128) == id
}

// CleanText 修复非法 UTF-8，清理控制字符并合并空白。上限为零时保留全部字符。
func CleanText(value string, maxRunes int) string {
	value = strings.ToValidUTF8(value, "\uFFFD")
	value = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, value)
	value = strings.Join(strings.Fields(value), " ")
	if maxRunes > 0 {
		count := 0
		for index := range value {
			if count == maxRunes {
				return strings.Clone(strings.TrimSpace(value[:index]))
			}
			count++
		}
	}
	return value
}

// SummarizeAgents 在截断前统计全部活跃会话，并返回独立的展示列表。
func SummarizeAgents(agents []Agent) (Counts, []Agent) {
	counts, active := CollectAgents(agents)
	if cap(active) > MaxAgents {
		active = slices.Clone(active[:min(len(active), MaxAgents)])
	}
	return counts, active
}

// CollectAgents 清理和排序全部活跃会话，并返回各状态的计数。
func CollectAgents(agents []Agent) (Counts, []Agent) {
	var counts Counts
	active := make([]Agent, 0, len(agents))
	for _, agent := range agents {
		switch agent.State {
		case StateWaitingInput:
			counts.Waiting++
		case StateRunning:
			counts.Running++
		case StateIdle:
			counts.Idle++
		default:
			continue
		}
		agent.SessionID = CleanText(agent.SessionID, MaxSessionID)
		agent.Harness = CleanText(agent.Harness, MaxHarness)
		agent.Project = CleanText(agent.Project, MaxProject)
		agent.Title = CleanText(agent.Title, MaxTitle)
		agent.Detail = CleanText(agent.Detail, MaxDetail)
		active = append(active, agent)
	}
	slices.SortStableFunc(active, func(a, b Agent) int {
		return cmp.Or(
			cmp.Compare(priority(b.State), priority(a.State)),
			cmp.Compare(b.UpdatedAt, a.UpdatedAt),
			cmp.Compare(a.SessionID, b.SessionID),
			cmp.Compare(a.Harness, b.Harness),
		)
	})
	return counts, active
}

// SortDevices 在快照副本上按在线状态、更新时间和标识排序。
func SortDevices(devices []DeviceSummary) []DeviceSummary {
	devices = SortAllDevices(devices)
	return devices[:min(len(devices), MaxDevices)]
}

// SortAllDevices 按设备端的排序规则保留所有设备。
func SortAllDevices(devices []DeviceSummary) []DeviceSummary {
	if devices == nil {
		return []DeviceSummary{}
	}
	slices.SortFunc(devices, func(a, b DeviceSummary) int {
		return cmp.Or(
			cmp.Compare(devicePriority(b), devicePriority(a)),
			cmp.Compare(b.UpdatedAt, a.UpdatedAt),
			cmp.Compare(a.DeviceID, b.DeviceID),
		)
	})
	return devices
}

func devicePriority(device DeviceSummary) int {
	if device.Online {
		return priority(device.State)
	}
	return 0
}

func priority(state State) int {
	switch state {
	case StateWaitingInput:
		return 3
	case StateRunning:
		return 2
	case StateIdle:
		return 1
	default:
		return 0
	}
}
