package agent

import (
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"text/template"
)

const DefaultLaunchdLabel = "com.vibe-coding-relay.agent"

type LaunchdOptions struct {
	Label      string
	Binary     string
	ConfigPath string
	LogDir     string
}

var plistTemplate = template.Must(template.New("launchd").Funcs(template.FuncMap{
	"xml": func(value string) string {
		var escaped strings.Builder
		_ = xml.EscapeText(&escaped, []byte(value))
		return escaped.String()
	},
}).Parse(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
  <dict>
    <key>Label</key>
    <string>{{xml .Label}}</string>
    <key>ProgramArguments</key>
    <array>
      <string>{{xml .Binary}}</string>
      <string>daemon</string>
      <string>--config</string>
      <string>{{xml .ConfigPath}}</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <true/>
    <key>StandardOutPath</key>
    <string>{{xml .StdoutPath}}</string>
    <key>StandardErrorPath</key>
    <string>{{xml .StderrPath}}</string>
  </dict>
</plist>
`))

func WriteLaunchdPlist(output io.Writer, options LaunchdOptions) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("launchd-plist 仅支持 macOS")
	}
	if options.Label == "" {
		options.Label = DefaultLaunchdLabel
	}
	binary, err := binaryPath(options.Binary)
	if err != nil {
		return err
	}
	config, _, err := ConfigPath(options.ConfigPath)
	if err != nil {
		return err
	}
	config, err = filepath.Abs(config)
	if err != nil {
		return err
	}
	if options.LogDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("无法确定日志目录：%w", err)
		}
		options.LogDir = filepath.Join(home, "Library", "Logs", "vibe-agent")
	}
	logDir, err := filepath.Abs(options.LogDir)
	if err != nil {
		return err
	}
	return plistTemplate.Execute(output, struct {
		Label, Binary, ConfigPath, StdoutPath, StderrPath string
	}{options.Label, binary, config, filepath.Join(logDir, "vibe-agent.log"), filepath.Join(logDir, "vibe-agent.err.log")})
}
