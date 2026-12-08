package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"text/tabwriter"
	"time"

	"home-hub-cloud/internal/model"
)

type StatusSnapshot struct {
	model.DeviceSnapshot
	LastReportAt int64 `json:"lastReportAt"`
}

func QueryStatus(parent context.Context, socket string) (StatusSnapshot, error) {
	client, err := openLocalClient(socket)
	if err != nil {
		return StatusSnapshot{}, err
	}
	return queryStatus(parent, client)
}

func queryStatus(parent context.Context, client *localClient) (StatusSnapshot, error) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	request, err := client.newRequest(ctx, http.MethodGet, "/status", nil)
	if err != nil {
		return StatusSnapshot{}, err
	}
	response, err := client.Do(request)
	if err != nil {
		return StatusSnapshot{}, fmt.Errorf("无法连接本机代理：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return StatusSnapshot{}, fmt.Errorf("本机代理状态查询返回 HTTP %d", response.StatusCode)
	}
	var status StatusSnapshot
	if err := json.NewDecoder(io.LimitReader(response.Body, model.MaxReportBytes)).Decode(&status); err != nil {
		return StatusSnapshot{}, fmt.Errorf("本机代理状态响应无效：%w", err)
	}
	return status, nil
}

func WriteStatusTable(output io.Writer, status StatusSnapshot) error {
	if _, err := fmt.Fprintf(output, "%s (%s)  %s  等待 %d  运行 %d  空闲 %d\n最近成功上报  %s\n",
		status.DeviceName, status.DeviceID, status.State, status.Counts.Waiting, status.Counts.Running,
		status.Counts.Idle, formatTime(status.LastReportAt)); err != nil {
		return err
	}
	table := tabwriter.NewWriter(output, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "会话\tHarness\t项目\t标题\t状态\t详情\t更新时间")
	for _, entry := range status.Agents {
		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			entry.SessionID, entry.Harness, entry.Project, entry.Title, entry.State, entry.Detail, formatTime(entry.UpdatedAt))
	}
	return table.Flush()
}

func formatTime(unix int64) string {
	if unix == 0 {
		return "尚无"
	}
	return time.Unix(unix, 0).Local().Format("2006-01-02 15:04:05 MST")
}
