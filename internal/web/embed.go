package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var bundled embed.FS

// DistFS 返回内嵌管理台的根目录。
func DistFS() (fs.FS, error) { return fs.Sub(bundled, "dist") }
