package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"text/tabwriter"
	"time"

	"home-hub-cloud/agent/internal/model"
)

type StatusSnapshot struct {
	model.DeviceSnapshot
	LastReportAt  int64              `json:"lastReportAt"`
	Connected     bool               `json:"connected"`
	LastLatencyMs int64              `json:"lastLatencyMs"`
	LastError     string             `json:"lastError"`
	RelayURL      string             `json:"relayUrl"`
	Antigravity   *AntigravityStatus `json:"antigravity,omitempty"`
}

type AntigravityStatus struct {
	Enabled          bool   `json:"enabled"`
	CLIInstalled     bool   `json:"cliInstalled"`
	CLIPath          string `json:"cliPath,omitempty"`
	CLIVersion       string `json:"cliVersion,omitempty"`
	VersionSupported bool   `json:"versionSupported"`
	AuthStatus       string `json:"authStatus,omitempty"`
	AccountEmail     string `json:"accountEmail,omitempty"`
	Matched          bool   `json:"matched"`
	AccountID        string `json:"accountId,omitempty"`
	LastSuccessAt    int64  `json:"lastSuccessAt"`
	LastAttemptAt    int64  `json:"lastAttemptAt"`
	LastError        string `json:"lastError,omitempty"`
	NextSyncAt       int64  `json:"nextSyncAt"`
}

// 专用管道仅接受请求序号，不能传入路径、命令或写操作。每次都生成新的本机快照。
func (d *daemon) statusPipe(ctx context.Context, input io.Reader, output io.Writer) {
	reader := bufio.NewScanner(input)
	reader.Buffer(make([]byte, 128), 128)
	encoder := json.NewEncoder(output)
	for reader.Scan() && ctx.Err() == nil {
		id, err := strconv.ParseUint(reader.Text(), 10, 53)
		if err != nil || id == 0 {
			return
		}
		reply := struct {
			ID     uint64         `json:"id"`
			Status StatusSnapshot `json:"status"`
		}{id, d.statusSnapshot()}
		if encoder.Encode(reply) != nil {
			return
		}
	}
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

func RefreshAntigravity(parent context.Context, socket string) (AntigravityStatus, error) {
	client, err := openLocalClient(socket)
	if err != nil {
		return AntigravityStatus{}, err
	}
	return refreshAntigravity(parent, client)
}

func refreshAntigravity(parent context.Context, client *localClient) (AntigravityStatus, error) {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	request, err := client.newRequest(ctx, http.MethodPost, "/antigravity/refresh", nil)
	if err != nil {
		return AntigravityStatus{}, err
	}
	response, err := client.Do(request)
	if err != nil {
		return AntigravityStatus{}, fmt.Errorf("无法连接本机代理或等待 Antigravity 刷新超时")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return AntigravityStatus{}, fmt.Errorf("本机代理刷新 Antigravity 余量返回 HTTP %d", response.StatusCode)
	}
	var status AntigravityStatus
	if err := json.NewDecoder(io.LimitReader(response.Body, model.MaxReportBytes)).Decode(&status); err != nil {
		return AntigravityStatus{}, fmt.Errorf("本机代理的 Antigravity 状态响应无效")
	}
	return status, nil
}

func WriteAntigravityStatus(output io.Writer, status AntigravityStatus) error {
	var detail string
	switch {
	case status.LastAttemptAt != 0 && status.NextSyncAt == 0:
		detail = "正在同步"
	case status.LastError != "":
		detail = status.LastError
	case !status.Enabled && status.NextSyncAt == 0:
		detail = "已禁用"
	case !status.CLIInstalled:
		detail = "未检测到 agy，等待下次探测"
	case status.AuthStatus == "signed_out":
		detail = "未登录"
	case status.AuthStatus == "signed_in":
		detail = status.AccountEmail + "  未匹配账号"
		if status.Matched {
			detail = status.AccountEmail + "  已匹配账号"
		}
	default:
		detail = "等待同步"
	}
	_, err := fmt.Fprintf(output, "Antigravity 余量同步  %s  最近成功  %s\n", detail, formatTime(status.LastSuccessAt))
	return err
}

func WriteStatusTable(output io.Writer, status StatusSnapshot) error {
	if _, err := fmt.Fprintf(output, "%s (%s)  %s  等待 %d  运行 %d  空闲 %d\n最近成功上报  %s\n",
		status.DeviceName, status.DeviceID, status.State, status.Counts.Waiting, status.Counts.Running,
		status.Counts.Idle, formatTime(status.LastReportAt)); err != nil {
		return err
	}
	connection := "未连接"
	if status.Connected {
		connection = "已连接"
	}
	if _, err := fmt.Fprintf(output, "中转服务  %s  %s  最近耗时 %d 毫秒\n", status.RelayURL, connection, status.LastLatencyMs); err != nil {
		return err
	}
	if status.LastError != "" {
		if _, err := fmt.Fprintln(output, "最近上报错误 ", status.LastError); err != nil {
			return err
		}
	}
	if status.Antigravity != nil {
		if err := WriteAntigravityStatus(output, *status.Antigravity); err != nil {
			return err
		}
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
