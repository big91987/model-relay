package relay

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// The React console is built by `make console-build`; dist is a build
// artifact and is never committed. A missing dist makes the binary fail to
// compile instead of silently serving a stale page.
//
//go:embed all:web/dist
var assets embed.FS

// The browser entry must be served as HTML. Any other type (for example the
// application/octet-stream fallback) makes Chromium treat a navigation to
// /admin/ as a download instead of rendering the console.
var consoleContentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".svg":   "image/svg+xml",
	".woff2": "font/woff2",
	".png":   "image/png",
	".json":  "application/json; charset=utf-8",
}

// serveConsoleWeb serves only the React entry shell and its hashed assets.
// There is no SPA fallback: hash routing needs no server rewrite, and unknown
// /admin paths stay 404 instead of becoming fake pages.
func serveConsoleWeb(writer http.ResponseWriter, request *http.Request) {
	switch {
	case request.URL.Path == "/" || request.URL.Path == "/admin" || request.URL.Path == "/admin/" || request.URL.Path == "/admin/accept":
		serveConsoleAsset(writer, request, "index.html")
	case strings.HasPrefix(request.URL.Path, "/admin/assets/"):
		name := strings.TrimPrefix(request.URL.Path, "/admin/")
		if name == "" || strings.Contains(name, "..") || strings.HasPrefix(name, "/") || path.Clean(name) != name {
			http.NotFound(writer, request)
			return
		}
		serveConsoleAsset(writer, request, name)
	default:
		http.NotFound(writer, request)
	}
}

func serveConsoleAsset(writer http.ResponseWriter, request *http.Request, name string) {
	content, err := fs.ReadFile(assets, "web/dist/"+name)
	if err != nil {
		http.NotFound(writer, request)
		return
	}
	kind := consoleContentTypes[path.Ext(name)]
	if kind == "" {
		kind = "application/octet-stream"
	}
	writer.Header().Set("Content-Type", kind)
	_, _ = writer.Write(content)
}
