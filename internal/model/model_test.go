package model

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCleanText(t *testing.T) {
	input := " \t红\x00绿\u200b灯\r\n\t 调研\u2028👩\x7f\xff  "
	want := "红绿灯 调研 👩�"
	if got := CleanText(input, 0); got != want || !utf8.ValidString(got) {
		t.Fatalf("清理后得到 %q，期望 %q", got, want)
	}
	if got := CleanText(input, 4); got != "红绿灯" {
		t.Fatalf("截断后空白未清理，得到 %q", got)
	}
	long := strings.Repeat("项目🚦", MaxTitle)
	got := CleanText(long, MaxTitle)
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != MaxTitle || !strings.HasPrefix(long, got) {
		t.Fatalf("字符截断有误，得到 %q", got)
	}
}

func TestSummarizeAgents(t *testing.T) {
	input := []Agent{
		{SessionID: "z", State: StateRunning, UpdatedAt: 60},
		{SessionID: "b", State: StateWaitingInput, UpdatedAt: 15},
		{SessionID: "c", State: StateWaitingInput, UpdatedAt: 20},
		{SessionID: "a", State: StateWaitingInput, UpdatedAt: 15,
			Project: " 项目\n甲 ", Title: " 开发机\x00标题 ", Detail: strings.Repeat("详情", MaxDetail)},
		{SessionID: "a", State: StateRunning, UpdatedAt: 60},
		{SessionID: "坏状态", State: "busy", UpdatedAt: 999},
		{SessionID: "离线", State: StateOffline, UpdatedAt: 999},
	}
	for i := 0; i < 15; i++ {
		input = append(input, Agent{SessionID: fmt.Sprintf("idle-%02d", i), State: StateIdle, UpdatedAt: int64(i)})
	}
	counts, visible := SummarizeAgents(input)
	if counts != (Counts{Waiting: 3, Running: 2, Idle: 15}) || counts.OnlineState() != StateWaitingInput {
		t.Fatalf("会话计数有误，得到 %+v", counts)
	}
	ids := make([]string, 0, len(visible))
	for _, entry := range visible {
		ids = append(ids, entry.SessionID)
	}
	want := []string{"c", "a", "b", "a", "z", "idle-14", "idle-13", "idle-12", "idle-11", "idle-10", "idle-09", "idle-08"}
	if !slices.Equal(ids, want) || len(visible) != MaxAgents {
		t.Fatalf("会话排序或条数有误，得到 %v", ids)
	}
	if a := visible[1]; a.Project != "项目 甲" || a.Title != "开发机标题" ||
		utf8.RuneCountInString(a.Detail) != MaxDetail || !utf8.ValidString(a.Detail) {
		t.Fatalf("中文会话字段清理有误，得到 %+v", a)
	}
	if input[3].Project != " 项目\n甲 " {
		t.Fatalf("修改了原始会话，得到 %q", input[3].Project)
	}
	if (Counts{Running: 1, Idle: 2}).OnlineState() != StateRunning || (Counts{}).OnlineState() != StateIdle {
		t.Fatal("在线状态归约有误")
	}
}

func TestSortDevices(t *testing.T) {
	devices := []DeviceSummary{
		{DeviceID: "off-old", State: StateOffline, UpdatedAt: 98},
		{DeviceID: "run-later", Online: true, State: StateRunning, UpdatedAt: 5},
		{DeviceID: "run-a", Online: true, State: StateRunning, UpdatedAt: 1},
		{DeviceID: "run-b", Online: true, State: StateRunning, UpdatedAt: 1},
		{DeviceID: "wait", Online: true, State: StateWaitingInput},
		{DeviceID: "off-new", State: StateOffline, UpdatedAt: 99},
		{DeviceID: "idle", Online: true, State: StateIdle, UpdatedAt: 99},
	}
	want := []string{"wait", "run-later", "run-a", "run-b", "idle", "off-new", "off-old"}
	for i, entry := range SortDevices(devices) {
		if entry.DeviceID != want[i] {
			t.Fatalf("设备排序第 %d 项得到 %q，期望 %q", i, entry.DeviceID, want[i])
		}
	}
	for i := 0; i < 20; i++ {
		devices = append(devices, DeviceSummary{DeviceID: fmt.Sprint(i), State: StateOffline})
	}
	if got := SortDevices(devices); len(got) != MaxDevices || got[0].DeviceID != "wait" {
		t.Fatalf("设备列表截断有误，得到 %+v", got)
	}
	offline := (DeviceSummary{DeviceID: "abc", Online: true, State: StateRunning, Counts: Counts{Running: 3}, UpdatedAt: 2}).Offline()
	if offline != (DeviceSummary{DeviceID: "abc", State: StateOffline, UpdatedAt: 2}) {
		t.Fatalf("离线快照有误，得到 %+v", offline)
	}
}

func TestEmptyArraysAndIDs(t *testing.T) {
	_, agents := SummarizeAgents(nil)
	for field, list := range map[string]any{"agents": agents, "devices": SortDevices(nil)} {
		data, err := json.Marshal(list)
		if err != nil || string(data) != "[]" {
			t.Fatalf("%s 得到 %s，错误 %v", field, data, err)
		}
	}
	for _, id := range []string{"开发机", "mac-book", "a b", "a?b"} {
		if !ValidDeviceID(id) {
			t.Errorf("误拒设备标识 %q", id)
		}
	}
	for _, id := range []string{"", ".", "..", "a/b", "a\\b", "a\x00b", " a", "a\xff", strings.Repeat("灯", 129)} {
		if ValidDeviceID(id) {
			t.Errorf("误接受设备标识 %q", id)
		}
	}
}
