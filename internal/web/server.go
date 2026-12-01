// Package web serves the public link page, the click redirect and the HTMX admin.
package web

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IvanowGG/linkhub/internal/store"
)

//go:embed templates/*.html static/*
var assets embed.FS

const sessionCookie = "lh_session"

// Server holds the handler dependencies.
type Server struct {
	Store        *store.Store
	Log          *slog.Logger
	Version      string
	SecureCookie bool

	tpl     *template.Template
	limiter *limiter
}

// Handler builds the router.
func (s *Server) Handler() (http.Handler, error) {
	funcs := template.FuncMap{
		"spark": Sparkline,
		"sum": func(xs []int) int {
			t := 0
			for _, x := range xs {
				t += x
			}
			return t
		},
		"themes": func() []store.Theme { return store.Themes },
		"inc":    func(i int) int { return i + 1 },
		"plural": func(n int, one, many string) string {
			if n == 1 {
				return one
			}
			return many
		},
		"version": func() string { return s.Version },
		"row": func(sess store.Session, l store.Link, i, n int) rowData {
			return rowData{Session: sess, Link: l, First: i == 0, Last: i == n-1}
		},
	}
	tpl, err := template.New("").Funcs(funcs).ParseFS(assets, "templates/*.html")
	if err != nil {
		return nil, err
	}
	s.tpl = tpl
	s.limiter = newLimiter(10, 15*time.Minute)
	static, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", cacheStatic(http.FileServerFS(static))))
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /{$}", s.public)
	mux.HandleFunc("GET /go/{id}", s.redirect)
	mux.HandleFunc("GET /setup", s.setupForm)
	mux.HandleFunc("POST /setup", s.setupSubmit)
	mux.HandleFunc("GET /login", s.loginForm)
	mux.HandleFunc("POST /login", s.loginSubmit)
	mux.HandleFunc("POST /logout", s.auth(s.logout))
	mux.HandleFunc("GET /admin", s.auth(s.admin))
	mux.HandleFunc("POST /admin/profile", s.auth(s.saveProfile))
	mux.HandleFunc("POST /admin/links", s.auth(s.createLink))
	mux.HandleFunc("POST /admin/links/order", s.auth(s.reorder))
	mux.HandleFunc("GET /admin/links/{id}", s.auth(s.linkRow))
	mux.HandleFunc("GET /admin/links/{id}/edit", s.auth(s.linkEdit))
	mux.HandleFunc("POST /admin/links/{id}", s.auth(s.updateLink))
	mux.HandleFunc("POST /admin/links/{id}/toggle", s.auth(s.toggleLink))
	mux.HandleFunc("POST /admin/links/{id}/move", s.auth(s.moveLink))
	mux.HandleFunc("POST /admin/links/{id}/delete", s.auth(s.deleteLink))
	return s.headers(s.sameOrigin(s.requireSetup(mux))), nil
}

func cacheStatic(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		h.ServeHTTP(w, r)
	})
}

func (s *Server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; img-src 'self' data:; frame-ancestors 'self'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if origin := r.Header.Get("Origin"); origin != "" {
				if u, err := url.Parse(origin); err != nil || u.Host != r.Host {
					http.Error(w, "cross-origin request rejected", http.StatusForbidden)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireSetup(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "/setup" || p == "/healthz" || strings.HasPrefix(p, "/static/") {
			next.ServeHTTP(w, r)
			return
		}
		n, err := s.Store.CountUsers(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
		if n == 0 {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type ctxKey struct{}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		var sess store.Session
		if err == nil {
			sess, err = s.Store.GetSession(r.Context(), c.Value)
		}
		if err != nil {
			if r.Header.Get("HX-Request") == "true" {
				w.Header().Set("HX-Redirect", "/login")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if r.Method == http.MethodPost {
			token := r.Header.Get("X-CSRF-Token")
			if token == "" {
				token = r.PostFormValue("csrf")
			}
			if token != sess.CSRF {
				http.Error(w, "invalid CSRF token; reload the page", http.StatusForbidden)
				return
			}
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, sess)))
	}
}

func session(r *http.Request) store.Session {
	sess, _ := r.Context().Value(ctxKey{}).(store.Session)
	return sess
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.tpl.ExecuteTemplate(w, name, data); err != nil {
		s.Log.Error("render", "template", name, "err", err)
	}
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	s.Log.Error("request failed", "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	const ttl = 14 * 24 * time.Hour
	token, err := s.Store.CreateSession(r.Context(), userID, ttl)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, Secure: s.SecureCookie,
		SameSite: http.SameSiteLaxMode, MaxAge: int(ttl.Seconds())})
	return nil
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("bad id")
	}
	return id, nil
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// limiter allows `max` failures per key within `window`.
type limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string][]time.Time
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, hits: map[string][]time.Time{}}
}

func (l *limiter) recent(key string) []time.Time {
	var keep []time.Time
	for _, t := range l.hits[key] {
		if time.Since(t) < l.window {
			keep = append(keep, t)
		}
	}
	l.hits[key] = keep
	return keep
}

func (l *limiter) Blocked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recent(key)) >= l.max
}

func (l *limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hits[key] = append(l.recent(key), time.Now())
}

// Sparkline renders daily click counts as a small inline SVG bar chart.
func Sparkline(values []int) template.HTML {
	if len(values) == 0 {
		return ""
	}
	maxV := 1
	for _, v := range values {
		maxV = max(maxV, v)
	}
	const w, h, gap = 4.0, 22.0, 2.0
	var b strings.Builder
	total := 0
	for _, v := range values {
		total += v
	}
	fmt.Fprintf(&b, `<svg class="spark" viewBox="0 0 %.0f %.0f" role="img" aria-label="%d clicks in the last %d days">`, float64(len(values))*(w+gap), h, total, len(values))
	for i, v := range values {
		bh := 1.5 + float64(v)/float64(maxV)*(h-1.5)
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.0f" height="%.1f" rx="1"><title>%d</title></rect>`, float64(i)*(w+gap), h-bh, w, bh, v)
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String()) //nolint:gosec // numbers only
}
