package httpapi

import (
	"bufio"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// streamLogs writes a log stream either as plain text (one shot) or as
// Server-Sent Events when following.
func streamLogs(w http.ResponseWriter, r *http.Request, rc io.ReadCloser, follow bool) {
	defer rc.Close()
	if !follow {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.Copy(w, rc)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.Copy(w, rc)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	flusher.Flush()

	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(rc)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			_, _ = io.WriteString(w, ": ping\n\n")
			flusher.Flush()
		case line, ok := <-lines:
			if !ok {
				_, _ = io.WriteString(w, "event: end\ndata: \n\n")
				flusher.Flush()
				return
			}
			_, _ = io.WriteString(w, "data: "+line+"\n\n")
			flusher.Flush()
		}
	}
}

// spaHandler serves the embedded single-page app, falling back to index.html
// for client-side routes such as /invite/<code>.
func spaHandler(static fs.FS) http.Handler {
	if static == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "DockGate API is running; the web UI was not embedded in this build (run `make web`).", 200)
		})
	}
	fileServer := http.FileServer(http.FS(static))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if f, err := static.Open(p); err == nil {
			f.Close()
			if strings.HasPrefix(p, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		w.Header().Set("Cache-Control", "no-cache")
		fileServer.ServeHTTP(w, r2)
	})
}
