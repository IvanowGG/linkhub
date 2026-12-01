package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestProfile(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	p, err := s.GetProfile(ctx)
	if err != nil || p.Name != "My links" || p.Theme != "aurora" {
		t.Fatalf("default profile = %+v %v", p, err)
	}
	p = Profile{Name: "  Ada Lovelace ", Bio: "Engines", Theme: "paper"}
	if err := s.SaveProfile(ctx, &p); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetProfile(ctx)
	if got.Name != "Ada Lovelace" || got.Theme != "paper" || got.Initials() != "AL" {
		t.Fatalf("saved profile = %+v (%s)", got, got.Initials())
	}
	got.Avatar = "🚀"
	if got.Initials() != "🚀" {
		t.Fatal("avatar should win over initials")
	}
	for _, bad := range []Profile{{Name: "", Theme: "paper"}, {Name: "x", Theme: "neon"}, {Name: "x", Theme: "paper", Bio: strings.Repeat("b", 281)}, {Name: "x", Theme: "paper", Avatar: "abcde"}} {
		if err := s.SaveProfile(ctx, &bad); err == nil {
			t.Errorf("accepted invalid profile %+v", bad)
		}
	}
}

func TestLinkValidation(t *testing.T) {
	l := Link{Title: " Blog ", URL: "example.com/blog"}
	if err := l.Validate(); err != nil || l.URL != "https://example.com/blog" || l.Title != "Blog" {
		t.Fatalf("normalise: %+v %v", l, err)
	}
	if l.Host() != "example.com" {
		t.Fatalf("host = %q", l.Host())
	}
	for _, bad := range []Link{{Title: "", URL: "https://x.com"}, {Title: "x", URL: "javascript:alert(1)"}, {Title: "x", URL: "ftp://x.com"}, {Title: "x", URL: "https://x.com", Icon: "toolong"}} {
		if err := bad.Validate(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	mail := Link{Title: "Mail", URL: "mailto:me@example.com"}
	if err := mail.Validate(); err != nil {
		t.Errorf("mailto rejected: %v", err)
	}
}

func TestLinksOrderAndClicks(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	var ids []int64
	for _, title := range []string{"A", "B", "C"} {
		l := Link{Title: title, URL: "https://" + strings.ToLower(title) + ".com", Visible: true}
		if err := s.CreateLink(ctx, &l); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, l.ID)
	}
	titles := func() string {
		links, _ := s.Links(ctx, false)
		var b strings.Builder
		for _, l := range links {
			b.WriteString(l.Title)
		}
		return b.String()
	}
	if titles() != "ABC" {
		t.Fatalf("initial order %s", titles())
	}
	if err := s.Reorder(ctx, []int64{ids[2], ids[0], ids[1]}); err != nil || titles() != "CAB" {
		t.Fatalf("reorder: %v %s", err, titles())
	}
	if err := s.Reorder(ctx, []int64{ids[0], ids[1]}); err == nil {
		t.Fatal("partial reorder accepted")
	}
	if err := s.Reorder(ctx, []int64{ids[0], ids[0], ids[1]}); err == nil {
		t.Fatal("duplicate ids accepted")
	}
	if err := s.Reorder(ctx, []int64{ids[0], ids[1], 999}); err == nil || titles() != "CAB" {
		t.Fatal("unknown id accepted or order changed")
	}
	_ = s.Move(ctx, ids[2], 1) // C down
	if titles() != "ACB" {
		t.Fatalf("move down: %s", titles())
	}
	_ = s.Move(ctx, ids[0], -1) // A already first: no-op
	if titles() != "ACB" {
		t.Fatalf("move at edge changed order: %s", titles())
	}

	b, _ := s.GetLink(ctx, ids[1])
	b.Visible = false
	_ = s.UpdateLink(ctx, &b)
	if public, _ := s.Links(ctx, true); len(public) != 2 {
		t.Fatalf("hidden link shown: %d", len(public))
	}

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	_ = s.RecordClick(ctx, ids[0], now)
	_ = s.RecordClick(ctx, ids[0], now.Add(-time.Hour))
	_ = s.RecordClick(ctx, ids[0], now.AddDate(0, 0, -2))
	_ = s.RecordClick(ctx, ids[2], now.AddDate(0, 0, -20))
	stats, err := s.LinksWithStats(ctx, 14, now)
	if err != nil {
		t.Fatal(err)
	}
	a := stats[0]
	if a.Title != "A" || a.Clicks != 3 || len(a.Recent) != 14 || a.Recent[13] != 2 || a.Recent[11] != 1 {
		t.Fatalf("stats for A = %+v", a)
	}
	if n, _ := s.TotalClicks(ctx, now.AddDate(0, 0, -7)); n != 3 {
		t.Fatalf("total 7d = %d", n)
	}
	if err := s.DeleteLink(ctx, ids[0]); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.TotalClicks(ctx, time.Unix(0, 0)); n != 1 {
		t.Fatalf("clicks not deleted with link: %d", n)
	}
	if _, err := s.GetLink(ctx, ids[0]); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted link still found")
	}
}

func TestUsersAndSessions(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, err := s.CreateUser(ctx, "admin", "short"); err == nil {
		t.Fatal("short password accepted")
	}
	id, err := s.CreateUser(ctx, "admin", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, "admin", "nope nope nope"); !errors.Is(err, ErrBadCredentials) {
		t.Fatal("wrong password accepted")
	}
	if _, err := s.Authenticate(ctx, "ghost", "whatever-long"); !errors.Is(err, ErrBadCredentials) {
		t.Fatal("unknown user accepted")
	}
	if got, err := s.Authenticate(ctx, "admin", "correct horse battery"); err != nil || got != id {
		t.Fatal("login failed")
	}
	tok, _ := s.CreateSession(ctx, id, time.Hour)
	sess, err := s.GetSession(ctx, tok)
	if err != nil || sess.Username != "admin" || len(sess.CSRF) != 32 {
		t.Fatalf("session %+v %v", sess, err)
	}
	_ = s.DeleteSession(ctx, tok)
	if _, err := s.GetSession(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Fatal("session survived logout")
	}
}
