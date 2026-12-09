package server

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

func frontendHandler(webFS fs.FS, publicStatusEnabled func(context.Context) (bool, error)) http.Handler {
	files := http.FileServer(http.FS(webFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/registry.v1.") {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if path.Clean(r.URL.Path) == "/status" {
			w.Header().Set("Cache-Control", "no-store")
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			enabled, err := publicStatusEnabled(ctx)
			cancel()
			if err != nil {
				http.Error(w, "Service status is temporarily unavailable.", http.StatusServiceUnavailable)
				return
			}
			if !enabled {
				http.NotFound(w, r)
				return
			}
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" {
			name = "."
		}
		_, err := fs.Stat(webFS, name)
		if errors.Is(err, fs.ErrNotExist) && isFrontendRoute(r.URL.Path) {
			// Serve the entry page without redirecting away from the client route.
			entry := r.Clone(r.Context())
			entry.URL.Path = "/"
			entry.URL.RawPath = ""
			files.ServeHTTP(w, entry)
			return
		}
		files.ServeHTTP(w, r)
	})
}

func isFrontendRoute(urlPath string) bool {
	if path.Ext(urlPath) != "" {
		return false
	}
	switch strings.TrimSuffix(urlPath, "/") {
	case "/status", "/service-status", "/service-status/overview", "/service-status/configuration", "/service-status/public-preview", "/agents":
		return true
	}
	root := strings.Split(strings.Trim(urlPath, "/"), "/")[0]
	switch root {
	case "dashboard", "services", "environments", "health", "incidents", "alerts", "security", "network", "settings", "events":
		return true
	default:
		return false
	}
}
