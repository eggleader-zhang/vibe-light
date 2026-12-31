package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"strings"
	"testing"
)

func TestStatusPipeReadsFreshSnapshotsAndAcceptsOnlyIDs(t *testing.T) {
	const secret = "private-report-key"
	d, err := newDaemon(Config{RelayURL: "http://127.0.0.1:12345", Token: secret, DeviceID: "desktop-test", DeviceName: "local"}, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	d.statusPipe(t.Context(), strings.NewReader("1\n7\nnot-a-query\n8\n"), &out)
	if strings.Contains(out.String(), secret) {
		t.Fatal("状态响应含有上报密钥")
	}
	decoder := json.NewDecoder(&out)
	for _, id := range []int{1, 7} {
		var frame struct {
			ID     int            `json:"id"`
			Status StatusSnapshot `json:"status"`
		}
		if err := decoder.Decode(&frame); err != nil || frame.ID != id || frame.Status.DeviceID != "desktop-test" {
			t.Fatalf("状态请求 %d 失败：%v", id, err)
		}
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		t.Fatal("非只读命令被处理")
	}
}
