package agent

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEnableCodexHooksFeature(t *testing.T) {
	const original = "# 全局注释\nmodel = \"codex\"\n[other]\nhooks = false\n"
	const enabled = "[features]\nhooks = true\n"
	const prompt = "prompt = \"\"\"\n[features]\nhooks = false\n\"\"\"\n"
	for _, tc := range []struct {
		name          string
		before, after string
	}{
		{"新建", "", enabled},
		{"关闭", "[features]\nhooks = false\n", enabled},
		{"已开启", enabled, enabled},
		{"行尾注释", original + "[features] # 功能\n  hooks  = false  # 原注释\n[tools]\nenabled = true\n",
			original + "[features] # 功能\n  hooks  = true  # 原注释\n[tools]\nenabled = true\n"},
		{"引号和换行", "[ 'features' ]\r\n  \"hooks\"=false# 说明\r\n", "[ 'features' ]\r\n  \"hooks\"=true# 说明\r\n"},
		{"缺键", "[features]\n# hooks = false\nother = 1\n[next]\nhooks = false",
			enabled + "# hooks = false\nother = 1\n[next]\nhooks = false"},
		{"末行表头", "[features]", enabled},
		{"缺表", original, original + enabled},
		{"末尾没有换行", "model = 'test'", "model = 'test'\n" + enabled},
		{"忽略多行字符串", prompt, prompt + enabled},
		{"忽略提示词内同名键", "[features]\n" + prompt + "hooks = false", "[features]\n" + prompt + "hooks = true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "codex", "config.toml")
			backup := path + ".vibe-bak"
			if tc.before != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, path, tc.before)
			}
			if codexHooksEnabled(path) != (tc.before == tc.after) {
				t.Fatal("初始功能检测错误")
			}
			if err := enableCodexHooksFeature(path); err != nil {
				t.Fatal(err)
			}
			if got := string(readTestFile(t, path)); got != tc.after || !codexHooksEnabled(path) {
				t.Fatalf("更新后配置为 %q，期望 %q", got, tc.after)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := enableCodexHooksFeature(path); err != nil {
				t.Fatal(err)
			}
			again, err := os.Stat(path)
			if err != nil || !os.SameFile(info, again) || string(readTestFile(t, path)) != tc.after {
				t.Fatal("重复启用改写了配置")
			}
			if tc.before == "" || tc.before == tc.after {
				if _, err := os.Stat(backup); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("新建或未修改文件产生了无效备份")
				}
			} else {
				if got := string(readTestFile(t, backup)); got != tc.before {
					t.Fatal("未完整备份修改前的配置")
				}
				writeTestFile(t, path, "# 再次编辑\n[features]\nhooks=false\n")
				if err := enableCodexHooksFeature(path); err != nil || string(readTestFile(t, backup)) != tc.before {
					t.Fatal("覆盖了首次备份或再次启用失败")
				}
			}
		})
	}
}

func TestCodexFeatureSafety(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	for _, bad := range []string{"[features]\nhooks = 'false'\n", "prompt=\"\"\"\n[features]\nhooks=false"} {
		writeTestFile(t, path, bad)
		if enableCodexHooksFeature(path) == nil || string(readTestFile(t, path)) != bad {
			t.Fatal("覆盖了无法安全修改的配置")
		}
	}
	before := "[features]\nhooks = false # 保留\n"
	writeTestFile(t, path, before)
	if err := os.Mkdir(path+".vibe-bak", 0700); err != nil {
		t.Fatal(err)
	}
	if enableCodexHooksFeature(path) == nil || string(readTestFile(t, path)) != before {
		t.Fatal("备份失败仍覆盖了原文件")
	}
	if runtime.GOOS == "windows" {
		return
	}
	alias := filepath.Join(dir, "alias.toml")
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	if err := enableCodexHooksFeature(alias); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(alias)
	if err != nil || info.Mode()&os.ModeSymlink == 0 || !strings.Contains(string(readTestFile(t, path)), "true # 保留") ||
		string(readTestFile(t, alias+".vibe-bak")) != before {
		t.Fatal("修改破坏了符号链接或备份内容错误")
	}
}
