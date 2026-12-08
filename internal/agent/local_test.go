package agent

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAgentConfig(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	fileSocket := filepath.Join(dir, "file.sock")
	envSocket := filepath.Join(dir, "env.sock")
	contents := Config{RelayURL: "https://配置.example/relay", Token: "file", DeviceName: "文件名称", SocketPath: fileSocket}
	data, err := json.Marshal(map[string]string{
		"relayUrl": contents.RelayURL, "token": contents.Token, "deviceName": contents.DeviceName, "socketPath": contents.SocketPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, configPath, string(data))
	defaults := Config{RelayURL: "http://127.0.0.1:8080", DeviceID: "default", DeviceName: "默认", SocketPath: filepath.Join(dir, "default.sock")}
	env := map[string]string{"VIBE_TOKEN": "env", "VIBE_DEVICE_NAME": "环境名称", "VIBE_SOCKET_PATH": envSocket}
	lookup := func(key string) (string, bool) { value, ok := env[key]; return value, ok }
	config, err := loadConfig(configPath, true, defaults, lookup)
	if want := (Config{contents.RelayURL, "env", "default", "环境名称", envSocket}); err != nil || config != want {
		t.Fatalf("配置优先级有误，得到 %+v，错误 %v", config, err)
	}
	t.Setenv("VIBE_CONFIG", configPath)
	if got, explicit, err := ConfigPath(""); err != nil || got != configPath || !explicit {
		t.Fatalf("VIBE_CONFIG 路径得到 %q，显式 %t，错误 %v", got, explicit, err)
	}
	if got, _, err := ConfigPath(filepath.Join(dir, "cli.json")); err != nil || got != filepath.Join(dir, "cli.json") {
		t.Fatalf("命令行配置路径得到 %q，错误 %v", got, err)
	}
	t.Setenv("VIBE_SOCKET_PATH", envSocket)
	cliSocket := filepath.Join(dir, "cli.sock")
	if got, err := ResolveSocket(configPath, cliSocket); err != nil || got != cliSocket {
		t.Fatalf("命令行 Socket 路径得到 %q，错误 %v", got, err)
	}
	if got, err := ResolveSocket(configPath, ""); err != nil || got != envSocket {
		t.Fatalf("环境 Socket 路径得到 %q，错误 %v", got, err)
	}
	missing := filepath.Join(dir, "missing.json")
	if _, err := loadConfig(missing, true, defaults, lookup); err == nil {
		t.Fatal("显式指定的配置文件不存在时启动成功")
	}
	if _, err := loadConfig(missing, false, defaults, lookup); err != nil {
		t.Fatalf("默认配置不存在时无法加载默认值和环境变量：%v", err)
	}
	writeTestFile(t, configPath, `null`)
	if _, err := loadConfig(configPath, true, defaults, lookup); err == nil {
		t.Fatal("接受了无效的配置对象")
	}
}

func TestSocketKeepsExistingFiles(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "s")
	writeTestFile(t, socket, "保留我")
	if _, _, err := listenUnix(socket); err == nil || string(readTestFile(t, socket)) != "保留我" {
		t.Fatal("误清理了 Socket 路径上的普通文件")
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(socket, alias); err != nil {
		t.Fatal(err)
	}
	if _, _, err := listenUnix(alias); err == nil {
		t.Fatal("允许使用符号链接作为 Socket")
	}
}

func TestSocketLifecycle(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s")
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if errors.Is(err, os.ErrPermission) {
		t.Skipf("执行环境禁止绑定真实 Unix Socket：%v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	_, cleanup, err := listenUnix(socket)
	if err != nil {
		t.Fatalf("无法接管失效 Socket：%v", err)
	}
	defer cleanup()
	info, err := os.Lstat(socket)
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0600 {
		t.Fatalf("Socket 模式有误，得到 %v，错误 %v", info, err)
	}
	if _, _, err := listenUnix(socket); err == nil {
		t.Fatal("覆盖了正在运行的 Socket")
	}
	cleanup()
	if _, err := os.Lstat(socket); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("退出后 Socket 仍存在，错误 %v", err)
	}
}

func TestInstallMerge(t *testing.T) {
	dir := t.TempDir()
	codexDir, geminiDir := filepath.Join(dir, "codex"), filepath.Join(dir, "gemini")
	for _, path := range []string{codexDir, geminiDir} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	codexPath, antigravityPath := filepath.Join(codexDir, "hooks.json"), filepath.Join(geminiDir, "hooks.json")
	codexConfig := filepath.Join(codexDir, "config.toml")
	writeTestFile(t, codexPath, `{
		"meta":{"note":"用户设置"},
		"hooks":{
			"PreToolUse":[{"matcher":"Bash","other":true,"hooks":[
				{"type":"command","command":"user-command","custom":1},
				{"type":"command","command":"/old/vibe-agent hook --harness codex"}
			]}],
			"PreCompact":[{"hooks":[{"command":"用户自定义"}]}]
		}
	}`)
	writeTestFile(t, antigravityPath, `{
		"original":{"enabled":false,"未知属性":{"中文":"保留", "大数字":9007199254740993}},
		"vibe-coding-light":{"enabled":false}
	}`)
	toml := "[other]\nhooks = true\n[features]\n# hooks = true\nhooks = false\n"
	writeTestFile(t, codexConfig, toml)
	options := InstallOptions{
		Codex: true, Antigravity: true, CodexDir: codexDir, GeminiDir: geminiDir,
		Binary: filepath.Join(dir, "自定义 '程序'"), SocketPath: filepath.Join(dir, "本地 Socket"),
	}
	var messages bytes.Buffer
	if err := Install(options, &messages); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(messages.String(), "hooks = true") || string(readTestFile(t, codexConfig)) != toml {
		t.Fatalf("Codex 配置提示或只读检查有误，得到 %s", messages.String())
	}
	firstCodex, firstAnti := readTestFile(t, codexPath), readTestFile(t, antigravityPath)
	var codex struct {
		Meta  json.RawMessage            `json:"meta"`
		Hooks map[string]json.RawMessage `json:"hooks"`
	}
	decodeFile(t, firstCodex, &codex)
	if !strings.Contains(string(codex.Meta), "用户设置") || !strings.Contains(string(codex.Hooks["PreCompact"]), "用户自定义") {
		t.Fatalf("Codex 的无关配置发生变化，得到 %s", firstCodex)
	}
	for _, name := range []string{sessionStart, preToolUse, postToolUse, permissionRequest, userPromptSubmit, stop, sessionEnd} {
		var groups []matchedHooks
		decodeFile(t, codex.Hooks[name], &groups)
		own := groups[len(groups)-1]
		if len(own.Hooks) != 1 || own.Matcher != "" || own.Hooks[0] != makeHook(options.Binary, options.SocketPath, Codex, name) {
			t.Fatalf("Codex %s 的配置有误，得到 %+v", name, groups)
		}
		if name == preToolUse && (len(groups) != 2 || groups[0].Matcher != "Bash" || len(groups[0].Hooks) != 1 ||
			!strings.Contains(string(codex.Hooks[name]), `"custom": 1`) || !strings.Contains(string(codex.Hooks[name]), `"other": true`)) {
			t.Fatalf("混合组的用户配置发生变化，得到 %s", codex.Hooks[name])
		}
	}
	var anti map[string]json.RawMessage
	decodeFile(t, firstAnti, &anti)
	if len(anti) != 2 || !strings.Contains(string(anti["original"]), "9007199254740993") || !strings.Contains(string(anti["original"]), "保留") {
		t.Fatalf("Antigravity 的无关配置发生变化，得到 %s", firstAnti)
	}
	var group map[string]json.RawMessage
	decodeFile(t, anti["vibe-coding-light"], &group)
	var pre []matchedHooks
	decodeFile(t, group[preToolUse], &pre)
	if len(pre) != 1 || pre[0].Matcher != "ask_question" || len(pre[0].Hooks) != 1 ||
		pre[0].Hooks[0] != makeHook(options.Binary, options.SocketPath, Antigravity, preToolUse) {
		t.Fatalf("Antigravity 提问 Hook 配置不符，得到 %s", group[preToolUse])
	}
	var post []matchedHooks
	decodeFile(t, group[postToolUse], &post)
	if len(post) != 1 || post[0].Matcher != ".*" || len(post[0].Hooks) != 1 {
		t.Fatalf("Antigravity 工具完成 Hook 配置不符，得到 %s", group[postToolUse])
	}
	for _, name := range []string{sessionStart, preInvocation, postInvocation, stop} {
		var hooks []commandHook
		decodeFile(t, group[name], &hooks)
		if len(hooks) != 1 || hooks[0] != makeHook(options.Binary, options.SocketPath, Antigravity, name) {
			t.Errorf("Antigravity %s 配置有误，得到 %s", name, group[name])
		}
	}
	writeTestFile(t, codexConfig, "[features] # 功能\nhooks = true # 启用\n")
	messages.Reset()
	if err := Install(options, &messages); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(messages.String(), "hooks = true") || !bytes.Equal(firstCodex, readTestFile(t, codexPath)) || !bytes.Equal(firstAnti, readTestFile(t, antigravityPath)) {
		t.Fatal("已启用仍提示，或重复安装改变配置")
	}
	options.Binary = filepath.Join(dir, "新版程序")
	if err := Install(options, io.Discard); err != nil {
		t.Fatal(err)
	}
	finalCodex := readTestFile(t, codexPath)
	if !strings.Contains(string(finalCodex), "新版程序") || strings.Contains(string(finalCodex), "自定义 '程序'") ||
		strings.Count(string(finalCodex), codexMarker) != 7 {
		t.Fatalf("更换二进制后的 Hook 更新有误，得到 %s", finalCodex)
	}
	for _, path := range []string{codexDir, geminiDir} {
		matches, err := filepath.Glob(filepath.Join(path, ".vibe-hooks-*"))
		if err != nil || len(matches) != 0 {
			t.Fatalf("原子写入遗留临时文件，得到 %v，错误 %v", matches, err)
		}
	}
}

func TestInstallInvalidConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hooks.json")
	writeTestFile(t, path, `{"other":坏配置}`)
	if err := Install(InstallOptions{Antigravity: true, GeminiDir: dir, Binary: filepath.Join(dir, "bin"), SocketPath: filepath.Join(dir, "s")}, io.Discard); err == nil {
		t.Fatal("覆盖了无效的原始配置")
	}
	if string(readTestFile(t, path)) != `{"other":坏配置}` {
		t.Fatal("安装失败后原始配置发生变化")
	}
	if err := Install(InstallOptions{}, io.Discard); err == nil {
		t.Fatal("未指定安装目标时未提示")
	}
}

func TestLaunchdPlist(t *testing.T) {
	dir := t.TempDir()
	options := LaunchdOptions{
		Label: "com.example.代理", Binary: filepath.Join(dir, "bin&代理"),
		ConfigPath: filepath.Join(dir, "配置<1>.json"), LogDir: filepath.Join(dir, "日志目录"),
	}
	var output bytes.Buffer
	if err := WriteLaunchdPlist(&output, options); err != nil {
		t.Fatal(err)
	}
	var result struct {
		XMLName   xml.Name `xml:"plist"`
		Keys      []string `xml:"dict>key"`
		Strings   []string `xml:"dict>string"`
		Arguments []string `xml:"dict>array>string"`
	}
	if err := xml.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Keys) != 6 || len(result.Arguments) != 4 || result.Arguments[0] != options.Binary || result.Arguments[1] != "daemon" ||
		result.Arguments[2] != "--config" || result.Arguments[3] != options.ConfigPath || len(result.Strings) != 3 ||
		result.Strings[0] != options.Label || result.Strings[1] != filepath.Join(options.LogDir, "vibe-agent.log") {
		t.Fatalf("plist 字段有误，得到 %+v", result)
	}
}

func writeTestFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func decodeFile(t *testing.T, data []byte, destination any) {
	t.Helper()
	if err := json.Unmarshal(data, destination); err != nil {
		t.Fatalf("解析 JSON 失败：%v\n%s", err, data)
	}
}
