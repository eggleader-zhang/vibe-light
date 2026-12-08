package config

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestLoadDefaultsAndFallback(t *testing.T) {
	values := map[string]string{"HUB_MASTER_KEY": "test-master", "VIBE_TOKEN": "shared",
		"VIBE_VIEW_TOKEN": "view", "HUB_INGEST_TOKEN": "dedicated", "HUB_ADMIN_PASSWORD": "test-password"}
	cfg, err := load(func(k string) string { return values[k] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":8080" || cfg.DBPath() != "data/hub.db" || cfg.DeviceToken != "view" || cfg.IngestToken != "dedicated" ||
		cfg.DeviceTTL != 75*time.Second || cfg.SSEHeartbeat != 25*time.Second || cfg.AutoRefresh != 15*time.Minute ||
		bcrypt.CompareHashAndPassword(cfg.AdminHash, []byte(values["HUB_ADMIN_PASSWORD"])) != nil {
		t.Fatal("默认配置或鉴权回退不正确")
	}
	values["ADDR"], values["HUB_DEVICE_TOKEN"] = "[::1]:9090", "device"
	delete(values, "HUB_INGEST_TOKEN")
	cfg, err = load(func(k string) string { return values[k] })
	if err != nil || cfg.Addr != "[::1]:9090" || cfg.DeviceToken != "device" || cfg.IngestToken != "shared" {
		t.Fatal("监听地址或专用密钥回退不正确")
	}
}

func TestLoadRejectsInvalidValuesWithoutEcho(t *testing.T) {
	const marker = "sensitive-input-marker"
	for key, value := range map[string]string{
		"PORT": marker, "AUTO_REFRESH_MINUTES": "1000000000000000000", "HUB_OUTBOUND_PROXY": marker,
		"HUB_ADMIN_PASSWORD_HASH": marker, "HUB_ADMIN_PASSWORD": strings.Repeat(marker, 4), "HUB_MASTER_KEY": "",
	} {
		values := map[string]string{"HUB_MASTER_KEY": "test-master"}
		values[key] = value
		_, err := load(func(k string) string { return values[k] })
		if err == nil || strings.Contains(err.Error(), marker) {
			t.Fatalf("无效变量 %s 没有安全报错", key)
		}
	}
}
