package webui

import (
	"io/fs"
	"net/http"
	"strings"
)

// SPA 托管前端构建产物。没有扩展名的路径回退到 index.html，交给前端路由。
// 回退时直接写出文件。如果把请求路径改成 /index.html 再交给 FileServer，
// 它会 301 到 ./，浏览器把 /projects 这种深链解析回 /。
func SPA(fsys fs.FS) http.Handler {
	files := http.FileServer(http.FS(fsys))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		if _, err := fs.Stat(fsys, name); err != nil {
			if strings.Contains(name, ".") {
				http.NotFound(w, r)
				return
			}
			b, err := fs.ReadFile(fsys, "index.html")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(b)
			return
		}
		files.ServeHTTP(w, r)
	})
}
