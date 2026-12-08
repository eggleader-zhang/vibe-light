package server

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"

	"home-hub-cloud/internal/web"
)

var hashedAsset = regexp.MustCompile(`^assets/[^/]+-[a-zA-Z0-9_-]{8,}\.[a-zA-Z0-9]+$`)

func (s *Server) loadStatic(dir string) error {
	if dir == "" {
		var err error
		s.static, err = web.DistFS()
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return errors.New("无法打开 HUB_STATIC_DIR 指定的目录")
	}
	s.staticRoot, s.static = root, root.FS()
	return nil
}

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		sendError(w, http.StatusMethodNotAllowed, "请求方法不受支持")
		return
	}
	name := strings.Trim(r.URL.Path, "/")
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".db") ||
			strings.HasSuffix(part, ".db-wal") || strings.HasSuffix(part, ".db-shm") {
			notFound(w, r)
			return
		}
	}
	if name != "" && s.serveFile(w, r, name) {
		return
	}
	if inNamespace(name, "assets") || path.Ext(name) != "" || !s.serveFile(w, r, "index.html") {
		notFound(w, r)
	}
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, name string) bool {
	file, err := s.static.Open(name)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	content, ok := file.(io.ReadSeeker)
	if !ok {
		return false
	}
	cache := "no-cache"
	if hashedAsset.MatchString(name) {
		cache = "public, max-age=31536000, immutable"
	}
	w.Header().Set("Cache-Control", cache)
	http.ServeContent(w, r, info.Name(), info.ModTime(), content)
	return true
}
