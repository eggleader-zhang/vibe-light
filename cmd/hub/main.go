package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"home-hub-cloud/internal/config"
	"home-hub-cloud/internal/server"
)

func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run() error {
	check := flag.Bool("healthcheck", false, "检查本机 Home Hub 服务是否健康")
	flag.Parse()
	if flag.NArg() != 0 {
		return errors.New("不支持位置参数")
	}
	if *check {
		return healthcheck()
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	listener, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return errors.New("无法监听配置的 HTTP 地址")
	}
	defer listener.Close()
	s, err := server.New(ctx, cfg, server.Options{})
	if err != nil {
		return err
	}
	defer s.Close()
	log.Print("Home Hub HTTP 服务已启动")
	if len(cfg.AdminHash) == 0 {
		log.Print("管理员密码未配置，管理登录已关闭")
	}
	return s.Serve(listener)
}

func healthcheck() error {
	addr, err := config.LoadAddress()
	if err != nil {
		return err
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	client := &http.Client{
		Timeout:   2 * time.Second,
		Transport: &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer client.CloseIdleConnections()
	response, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return fmt.Errorf("Home Hub 自检失败：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("Home Hub 自检返回 HTTP %d", response.StatusCode)
	}
	return nil
}
