package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/IvanowGG/linkhub/internal/store"
)

type env struct {
	t      *testing.T
	srv    *httptest.Server
	client *http.Client
	store  *store.Store
	csrf   string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "web.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := &Server{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "test"}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return &env{t: t, srv: srv, store: st, client: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (e *env) do(method, path string, form url.Values, hx bool) (int, string, http.Header) {
	e.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if hx {
		req.Header.Set("HX-Request", "true")
		req.Header.Set("X-CSRF-Token", e.csrf)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

var csrfRe = regexp.MustCompile(`"X-CSRF-Token": "([0-9a-f]+)"`)

func (e *env) setup() {
	e.t.Helper()
	code, _, h := e.do("POST", "/setup", url.Values{"name": {"Ada Lovelace"}, "username": {"admin"}, "password": {"correct horse battery"}, "password2": {"correct horse battery"}}, false)
	if code != http.StatusSeeOther || h.Get("Location") != "/admin" {
		e.t.Fatalf("setup: %d %s", code, h.Get("Location"))
	}
	_, body, _ := e.do("GET", "/admin", nil, false)
	m := csrfRe.FindStringSubmatch(body)
	if m == nil {
		e.t.Fatal("no csrf token on admin page")
	}
	e.csrf = m[1]
}

func (e *env) addLink(title, u string) {
	e.t.Helper()
	code, body, _ := e.do("POST", "/admin/links", url.Values{"title": {title}, "url": {u}, "icon": {"🔗"}}, true)
	if code != 200 || !strings.Contains(body, title) {
		e.t.Fatalf("add link %s: %d", title, code)
	}
}

func TestSetupAndPublicPage(t *testing.T) {
	e := newEnv(t)
	if code, _, h := e.do("GET", "/", nil, false); code != http.StatusSeeOther || h.Get("Location") != "/setup" {
		t.Fatalf("before setup: %d", code)
	}
	if code, body, _ := e.do("GET", "/healthz", nil, false); code != 200 || !strings.Contains(body, `"status":"ok"`) {
		t.Fatalf("healthz %d %s", code, body)
	}
	if code, body, _ := e.do("POST", "/setup", url.Values{"name": {"A"}, "username": {"admin"}, "password": {"correct horse battery"}, "password2": {"other password!!"}}, false); code != 422 || !strings.Contains(body, "do not match") {
		t.Fatalf("mismatch %d", code)
	}
	e.setup()
	if code, _, _ := e.do("POST", "/setup", url.Values{"name": {"X"}, "username": {"evil"}, "password": {"correct horse battery"}, "password2": {"correct horse battery"}}, false); code != http.StatusForbidden {
		t.Fatalf("second setup allowed: %d", code)
	}
	e.addLink("My blog", "blog.example.com")
	code, body, _ := e.do("GET", "/", nil, false)
	if code != 200 || !strings.Contains(body, "Ada Lovelace") || !strings.Contains(body, "My blog") || !strings.Contains(body, ">AL<") {
		t.Fatalf("public page %d", code)
	}
	if !strings.Contains(body, "Edit page") {
		t.Error("admin should see the edit shortcut")
	}
	if _, body, _ := e.do("GET", "/?preview=1", nil, false); strings.Contains(body, "Edit page") {
		t.Error("preview should not show the edit shortcut")
	}
}

func TestClickRedirectCounts(t *testing.T) {
	e := newEnv(t)
	e.setup()
	e.addLink("Docs", "https://docs.example.com")
	links, _ := e.store.Links(context.Background(), false)
	id := links[0].ID
	path := "/go/" + itoa(id)
	code, _, h := e.do("GET", path, nil, false)
	if code != http.StatusFound || h.Get("Location") != "https://docs.example.com" {
		t.Fatalf("redirect: %d %s", code, h.Get("Location"))
	}
	req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
	req.Header.Set("User-Agent", "Slackbot-LinkExpanding 1.0")
	resp, _ := e.client.Do(req)
	_ = resp.Body.Close()
	req, _ = http.NewRequest("GET", e.srv.URL+path, nil)
	req.Header.Set("Sec-Purpose", "prefetch")
	resp, _ = e.client.Do(req)
	_ = resp.Body.Close()
	l, _ := e.store.GetLink(context.Background(), id)
	if l.Clicks != 1 {
		t.Fatalf("clicks = %d, want 1 (bots and prefetch ignored)", l.Clicks)
	}
	if code, _, _ := e.do("GET", "/go/999", nil, false); code != 404 {
		t.Fatalf("unknown link: %d", code)
	}
	if code, body, _ := e.do("GET", "/admin", nil, false); code != 200 || !strings.Contains(body, "<b>1</b> click") {
		t.Fatalf("admin click count: %d", code)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestHTMXLinkManagement(t *testing.T) {
	e := newEnv(t)
	e.setup()
	e.addLink("One", "https://one.example")
	e.addLink("Two", "https://two.example")
	e.addLink("Three", "https://three.example")
	ctx := context.Background()
	order := func() string {
		links, _ := e.store.Links(ctx, false)
		var s []string
		for _, l := range links {
			s = append(s, l.Title)
		}
		return strings.Join(s, ",")
	}
	links, _ := e.store.Links(ctx, false)
	one, two, three := links[0].ID, links[1].ID, links[2].ID

	// CSRF is required for HTMX posts.
	req, _ := http.NewRequest("POST", e.srv.URL+"/admin/links", strings.NewReader("title=x&url=x.com"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if resp, _ := e.client.Do(req); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("missing csrf: %d", resp.StatusCode)
	}
	if code, body, _ := e.do("POST", "/admin/links", url.Values{"title": {"Bad"}, "url": {"javascript:alert(1)"}}, true); code != 422 || !strings.Contains(body, "valid http") {
		t.Fatalf("invalid url: %d", code)
	}
	if code, _, h := e.do("POST", "/admin/links/"+itoa(three)+"/move?dir=up", url.Values{}, true); code != 200 || h.Get("HX-Trigger") != "links-changed" {
		t.Fatalf("move: %d", code)
	}
	if order() != "One,Three,Two" {
		t.Fatalf("after move: %s", order())
	}
	form := url.Values{"id": {itoa(two), itoa(one), itoa(three)}}
	if code, _, _ := e.do("POST", "/admin/links/order", form, true); code != 200 || order() != "Two,One,Three" {
		t.Fatalf("drag order: %d %s", code, order())
	}
	if code, body, _ := e.do("GET", "/admin/links/"+itoa(one)+"/edit", nil, true); code != 200 || !strings.Contains(body, `name="title" value="One"`) {
		t.Fatalf("edit form: %d", code)
	}
	if code, body, _ := e.do("POST", "/admin/links/"+itoa(one), url.Values{"title": {"Uno"}, "url": {"https://uno.example"}, "icon": {"1️⃣"}}, true); code != 200 || !strings.Contains(body, "Uno") {
		t.Fatalf("update: %d", code)
	}
	if code, body, _ := e.do("POST", "/admin/links/"+itoa(two)+"/toggle", url.Values{}, true); code != 200 || !strings.Contains(body, "hidden-link") {
		t.Fatalf("toggle: %d", code)
	}
	if _, body, _ := e.do("GET", "/", nil, false); strings.Contains(body, ">Two<") {
		t.Error("hidden link on the public page")
	}
	if code, body, _ := e.do("POST", "/admin/links/"+itoa(three)+"/delete", url.Values{}, true); code != 200 || strings.Contains(body, "Three") {
		t.Fatalf("delete: %d", code)
	}
	if code, _, _ := e.do("GET", "/admin/links/999/edit", nil, true); code != 404 {
		t.Fatalf("missing link: %d", code)
	}
}

func TestProfileUpdate(t *testing.T) {
	e := newEnv(t)
	e.setup()
	code, body, h := e.do("POST", "/admin/profile", url.Values{"name": {"Grace Hopper"}, "bio": {"Compilers"}, "avatar": {"⚓"}, "theme": {"sunset"}}, true)
	if code != 200 || !strings.Contains(body, "Profile saved") || h.Get("HX-Trigger") != "profile-saved" {
		t.Fatalf("save profile: %d", code)
	}
	_, page, _ := e.do("GET", "/", nil, false)
	if !strings.Contains(page, "theme-sunset") || !strings.Contains(page, "Grace Hopper") || !strings.Contains(page, "⚓") {
		t.Fatal("profile not applied on the public page")
	}
	if code, body, _ := e.do("POST", "/admin/profile", url.Values{"name": {""}, "theme": {"sunset"}}, true); code != 422 || !strings.Contains(body, "Name must be") {
		t.Fatalf("invalid profile: %d", code)
	}
}

func TestLoginLogoutAndRateLimit(t *testing.T) {
	e := newEnv(t)
	e.setup()
	if code, _, _ := e.do("POST", "/logout", url.Values{"csrf": {e.csrf}}, false); code != http.StatusSeeOther {
		t.Fatalf("logout: %d", code)
	}
	if code, _, h := e.do("GET", "/admin", nil, false); code != http.StatusSeeOther || h.Get("Location") != "/login" {
		t.Fatal("admin reachable after logout")
	}
	if code, _, h := e.do("POST", "/admin/links", url.Values{}, true); code != 401 || h.Get("HX-Redirect") != "/login" {
		t.Fatalf("htmx after logout: %d", code)
	}
	for i := 0; i < 10; i++ {
		e.do("POST", "/login", url.Values{"username": {"admin"}, "password": {"wrong password"}}, false)
	}
	if code, body, _ := e.do("POST", "/login", url.Values{"username": {"admin"}, "password": {"correct horse battery"}}, false); code != 429 || !strings.Contains(body, "Too many") {
		t.Fatalf("rate limit: %d", code)
	}
}

func TestSparkline(t *testing.T) {
	svg := string(Sparkline([]int{0, 2, 4}))
	if strings.Count(svg, "<rect") != 3 || !strings.Contains(svg, `aria-label="6 clicks in the last 3 days"`) {
		t.Fatalf("sparkline = %s", svg)
	}
	if Sparkline(nil) != "" {
		t.Fatal("empty sparkline")
	}
}
