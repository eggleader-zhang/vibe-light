package crypto

import (
	"bytes"
	"errors"
	"testing"
)

func TestEnvelope(t *testing.T) {
	key, err := New("synthetic-test-key")
	if err != nil {
		t.Fatal(err)
	}
	message := []byte("synthetic-test-secret")
	n1, sealed, err := key.Seal(message, "account-a")
	if err != nil || len(n1) != 12 || bytes.Contains(sealed, message) {
		t.Fatal("信封格式或密文不正确")
	}
	n2, second, err := key.Seal(message, "account-a")
	if err != nil || bytes.Equal(n1, n2) || bytes.Equal(sealed, second) {
		t.Fatal("重复加密没有生成独立随机数")
	}
	got, err := key.Open(n1, sealed, "account-a")
	if err != nil || !bytes.Equal(got, message) {
		t.Fatal("加密往返失败")
	}
	other, _ := New("different-test-key")
	for _, test := range []struct {
		key   *Envelope
		nonce []byte
		aad   string
	}{{key, n1, "account-b"}, {other, n1, "account-a"}, {key, n1[:11], "account-a"}} {
		if _, err := test.key.Open(test.nonce, sealed, test.aad); !errors.Is(err, ErrEnvelope) {
			t.Fatal("无效密钥、随机数或 AAD 没有拒绝")
		}
	}
	sealed[0] ^= 1
	if _, err := key.Open(n1, sealed, "account-a"); !errors.Is(err, ErrEnvelope) {
		t.Fatal("密文篡改没有拒绝")
	}
}
