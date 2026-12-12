package agent

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

var (
	featuresHeader = regexp.MustCompile(`^\[\s*(?:features|"features"|'features')\s*\]\s*(?:#.*)?$`)
	hooksKey       = regexp.MustCompile(`^(?:hooks|"hooks"|'hooks')\s*=\s*`)
)

func enableCodexHooksFeature(path string) error {
	_, err := editHarnessFile(path, func(before []byte) ([]byte, error) {
		after, err := withCodexHooks(string(before))
		return []byte(after), err
	})
	return err
}

func codexHooksEnabled(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	before := string(data)
	after, err := withCodexHooks(before)
	return err == nil && before == after
}

// 只替换布尔值或插入缺少的行，不重新序列化用户的 TOML。
func withCodexHooks(text string) (string, error) {
	newline := "\n"
	if strings.Contains(text, "\r\n") {
		newline = "\r\n"
	}
	insert, offset := -1, 0
	var syntax tomlLines
	for raw := range strings.SplitAfterSeq(text, "\n") {
		start := offset
		offset += len(raw)
		if syntax.multiline != "" || syntax.depth != 0 {
			syntax.advance(raw)
			continue
		}
		line := strings.TrimSpace(strings.TrimPrefix(raw, "\uFEFF"))
		if strings.HasPrefix(line, "[") {
			if insert >= 0 {
				break
			}
			if featuresHeader.MatchString(line) {
				insert = offset
			}
			continue
		}
		if insert >= 0 {
			if key := hooksKey.FindString(line); key != "" {
				value, _, _ := strings.Cut(line[len(key):], "#")
				switch strings.TrimSpace(value) {
				case "true":
					return text, nil
				case "false":
					pos := start + strings.Index(raw, line) + len(key)
					return text[:pos] + "true" + text[pos+len("false"):], nil
				default:
					return "", fmt.Errorf("Codex 的 [features] hooks 必须是布尔值，请检查 config.toml")
				}
			}
		}
		syntax.advance(raw)
	}
	if syntax.multiline != "" || syntax.depth != 0 {
		return "", fmt.Errorf("Codex 配置包含未闭合的字符串或数组，无法安全修改")
	}
	addition := ""
	if insert < 0 {
		insert = len(text)
		addition = "[features]" + newline
	}
	if insert > 0 && text[insert-1] != '\n' {
		addition = newline + addition
	}
	return text[:insert] + addition + "hooks = true" + newline + text[insert:], nil
}

// 跳过多行字符串和数组中的示例配置，避免把提示词里的表头当作实际配置。
type tomlLines struct {
	multiline string
	depth     int
}

func (s *tomlLines) advance(line string) {
	var quote byte
	for i := 0; i < len(line); i++ {
		ch := line[i]
		switch {
		case s.multiline != "":
			if ch == '\\' && s.multiline == `"""` {
				i++
			} else if strings.HasPrefix(line[i:], s.multiline) {
				s.multiline = ""
				i += 2
				for i+1 < len(line) && line[i+1] == ch {
					i++
				}
			}
		case quote != 0:
			if ch == '\\' && quote == '"' {
				i++
			} else if ch == quote {
				quote = 0
			}
		case ch == '#':
			return
		case ch == '"' || ch == '\'':
			if i+2 < len(line) && line[i+1] == ch && line[i+2] == ch {
				s.multiline = line[i : i+3]
				i += 2
			} else {
				quote = ch
			}
		case ch == '[' || ch == '{':
			s.depth++
		case ch == ']' || ch == '}':
			s.depth--
		}
	}
}
