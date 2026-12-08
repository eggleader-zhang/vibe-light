package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"home-hub-cloud/internal/relay"
)

func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run() error {
	check := flag.Bool("healthcheck", false, "检查本机中转服务是否健康")
	flag.Parse()
	if flag.NArg() != 0 {
		return fmt.Errorf("不支持位置参数")
	}
	if *check {
		return healthcheck()
	}
	config, err := relay.LoadConfig()
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", ":"+config.Port)
	if err != nil {
		return fmt.Errorf("监听端口失败：%w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("中转服务已监听端口 %s", config.Port)
	return relay.New(config).Serve(ctx, listener)
}

func healthcheck() error {
	port, err := relay.LoadPort()
	if err != nil {
		return err
	}
	client := &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	response, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return fmt.Errorf("中转服务自检失败：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("中转服务自检返回 HTTP %d", response.StatusCode)
	}
	return nil
}
