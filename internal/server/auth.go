package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

type accountContextKey struct{}

func (s *Service) Access(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		write := r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions
		if write {
			if origin := r.Header.Get("Origin"); origin != "" {
				parsed, err := url.Parse(origin)
				if err != nil || !strings.EqualFold(parsed.Host, r.Host) || (parsed.Scheme != "http" && parsed.Scheme != "https") {
					http.Error(w, "Cross-origin changes are blocked", http.StatusForbidden)
					return
				}
			}
			site := r.Header.Get("Sec-Fetch-Site")
			if site == "cross-site" || site == "same-site" {
				http.Error(w, "Cross-origin changes are blocked", http.StatusForbidden)
				return
			}
		}
		path := r.URL.Path
		if strings.HasPrefix(path, "/api/") || path == "/openapi.json" || path == "/openapi.yaml" || path == "/docs" || strings.HasPrefix(path, "/schemas/") {
			w.Header().Set("Cache-Control", "private, no-store")
			if path != "/api/auth/session" && path != "/api/auth/setup" {
				user, err := s.sessionUser(r)
				if errors.Is(err, errNoSession) {
					http.Error(w, "Sign in to Meshara", http.StatusUnauthorized)
					return
				}
				if err != nil {
					http.Error(w, "Unable to check session", http.StatusInternalServerError)
					return
				}
				trash := strings.HasPrefix(path, "/api/projects/") && strings.HasSuffix(path, "/trash")
				if (write || trash || path == "/api/users" || path == "/api/library-directories") && user.Role != "admin" {
					http.Error(w, "Administrator access required", http.StatusForbidden)
					return
				}
				r = r.WithContext(context.WithValue(r.Context(), accountContextKey{}, user))
			}
		}
		next.ServeHTTP(w, r)
	})
}
