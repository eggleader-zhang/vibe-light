package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode"

	"home-hub-cloud/agent/internal/model"
)

type ConnectionResult struct {
	OK                 bool   `json:"ok"`
	NormalizedRelayURL string `json:"normalizedRelayUrl"`
	Endpoint           string `json:"endpoint"`
	StatusCode         int    `json:"statusCode"`
	LatencyMs          int64  `json:"latencyMs"`
	Error              string `json:"error"`
}

func reportClient(timeout time.Duration) *http.Client {
	client := &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if transport, ok := http.DefaultTransport.(*http.Transport); ok {
		client.Transport = transport.Clone()
	}
	return client
}

func (c *Config) prepareReport() (string, error) {
	c.Token = strings.TrimSpace(c.Token)
	c.DeviceName = model.CleanText(c.DeviceName, model.MaxDeviceName)
	if err := c.normalizeRelay(); err != nil {
		return "", err
	}
	endpoint, err := c.reportURL()
	if err != nil {
		return "", err
	}
	if c.Token == "" || strings.IndexFunc(c.Token, unicode.IsControl) >= 0 {
		return endpoint, fmt.Errorf("请配置有效的设备令牌（Token）")
	}
	return endpoint, nil
}

// TestConnection 仅发送一次空会话上报，标准输入中的字段只对本次探测生效。
func TestConnection(ctx context.Context, configPath string, input io.Reader) ConnectionResult {
	path, required, err := ConfigPath(configPath)
	if err != nil {
		return ConnectionResult{Error: err.Error()}
	}
	cfg, err := loadConfig(path, required && input == nil, DefaultConfig(), os.LookupEnv)
	if err != nil {
		return ConnectionResult{Error: err.Error()}
	}
	if input != nil {
		if err := applyConfigJSON(&cfg, input); err != nil {
			return ConnectionResult{Error: err.Error()}
		}
	}
	endpoint, err := cfg.prepareReport()
	result := ConnectionResult{NormalizedRelayURL: cfg.publicText(cfg.RelayURL), Endpoint: cfg.publicText(endpoint)}
	if err != nil {
		result.Error = err.Error()
		return result
	}
	client := reportClient(6 * time.Second)
	defer client.CloseIdleConnections()
	report := model.Report{DeviceName: cfg.publicText(cfg.DeviceName), Agents: []model.Agent{}}
	result.StatusCode, result.LatencyMs, err = putReport(ctx, client, endpoint, cfg.Token, report)
	if err != nil {
		result.Error = err.Error()
	} else {
		result.OK = true
	}
	return result
}

func putReport(ctx context.Context, client *http.Client, endpoint, token string, report model.Report) (int, int64, error) {
	return putJSONReport(ctx, client, endpoint, token, report, nil)
}

// 只解码成功响应，不转发错误正文、重定向地址或底层网络错误原文，避免中转服务回显令牌。
func putJSONReport(ctx context.Context, client *http.Client, endpoint, token string, report, result any) (int, int64, error) {
	data, err := json.Marshal(report)
	if err != nil {
		return 0, 0, fmt.Errorf("无法编码设备上报数据")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(data))
	if err != nil {
		return 0, 0, fmt.Errorf("无法创建上报请求，请检查中转地址")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	start := time.Now()
	response, err := client.Do(request)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return 0, latency, reportNetworkError(err)
	}
	defer response.Body.Close()
	code := response.StatusCode
	if result != nil && code >= 200 && code < 300 {
		const limit = 64 << 10
		body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
		if err != nil || len(body) > limit || len(body) != 0 && json.Unmarshal(body, result) != nil {
			return code, latency, fmt.Errorf("中转服务的上报响应无效")
		}
		return code, latency, nil
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	var hint string
	switch {
	case code >= 200 && code < 300:
		return code, latency, nil
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		hint = "Token 鉴权失败，请检查设备令牌是否正确"
	case code >= 300 && code < 400:
		hint = "发生重定向，请检查 HTTPS/HTTP 协议或反向代理路径前缀"
	case code == http.StatusNotFound:
		hint = "接口路径不存在，请检查地址是否漏填路径前缀（如 /home-hub）"
	case code >= 500:
		hint = "中转服务异常，请检查服务和反向代理的运行状态"
	default:
		hint = "上报请求被拒绝，请检查设备标识、中转地址和上报配置"
	}
	return code, latency, fmt.Errorf("HTTP %d：%s", code, hint)
}

func reportNetworkError(err error) error {
	var network net.Error
	var dns *net.DNSError
	var certificate *tls.CertificateVerificationError
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("上报请求已取消")
	case errors.As(err, &network) && network.Timeout():
		return fmt.Errorf("连接中转服务超时，请检查网络和服务状态")
	case errors.As(err, &dns):
		return fmt.Errorf("无法解析中转主机名，请检查域名和 DNS 设置")
	case errors.As(err, &certificate):
		return fmt.Errorf("HTTPS 证书验证失败，请检查证书和中转域名")
	default:
		return fmt.Errorf("无法连接中转服务，请检查网络、地址、端口和 HTTPS/HTTP 协议")
	}
}
