package agent

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
)

const (
	localTokenHeader = "X-Vibe-Local-Token"
	localTokenBytes  = 32
	localEndpointMax = 1024
)

type localEndpoint struct {
	Address string `json:"address"`
	Token   string `json:"token"`
}

func newLocalEndpoint(address string) localEndpoint {
	var token [localTokenBytes]byte
	rand.Read(token[:])
	return localEndpoint{Address: address, Token: hex.EncodeToString(token[:])}
}

func (e localEndpoint) write(w io.Writer) error {
	return json.NewEncoder(w).Encode(e)
}

func readLocalEndpoint(r io.Reader) (localEndpoint, error) {
	data, err := io.ReadAll(io.LimitReader(r, localEndpointMax+1))
	if err != nil {
		return localEndpoint{}, err
	}
	var e localEndpoint
	if len(data) > localEndpointMax || json.Unmarshal(data, &e) != nil {
		return localEndpoint{}, fmt.Errorf("本机端点文件格式无效")
	}
	host, port, err := net.SplitHostPort(e.Address)
	if err != nil || host != "127.0.0.1" {
		return localEndpoint{}, fmt.Errorf("本机端点必须使用 IPv4 环回地址")
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 || e.Address != net.JoinHostPort(host, strconv.FormatUint(number, 10)) {
		return localEndpoint{}, fmt.Errorf("本机端点端口无效")
	}
	if token, err := hex.DecodeString(e.Token); err != nil || len(token) != localTokenBytes {
		return localEndpoint{}, fmt.Errorf("本机端点令牌无效")
	}
	return e, nil
}

func requireLocalToken(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values(localTokenHeader)
		if len(values) != 1 || subtle.ConstantTimeCompare([]byte(values[0]), []byte(token)) != 1 {
			http.Error(w, "本机端点鉴权失败", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
