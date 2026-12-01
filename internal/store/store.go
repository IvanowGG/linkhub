// Package store keeps the profile, links, click events and admin accounts in SQLite.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite" // pure-Go SQLite driver
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// ErrBadCredentials is returned for a wrong username or password.
var ErrBadCredentials = errors.New("wrong username or password")

// Themes available for the public page.
var Themes = []Theme{
	{"aurora", "Aurora", "#6d5dfc", "#0f1024"},
	{"paper", "Paper", "#1f1f1f", "#f5f0e6"},
	{"sunset", "Sunset", "#ff7a59", "#2a1636"},
	{"forest", "Forest", "#4caf7a", "#0f1d17"},
	{"ocean", "Ocean", "#1ea5e9", "#e8f4fb"},
	{"mono", "Mono", "#ffffff", "#111111"},
}

// Theme is a named colour scheme (accent and background are used for the picker swatch).
type Theme struct {
	ID, Name, Accent, Background string
}

// ValidTheme reports whether id is a known theme.
func ValidTheme(id string) bool {
	for _, t := range Themes {
		if t.ID == id {
			return true
		}
	}
	return false
}

// Store wraps the database.
type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS users (
	id INTEGER PRIMARY KEY,
	username TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
	token TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	csrf TEXT NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS profile (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	name TEXT NOT NULL,
	bio TEXT NOT NULL DEFAULT '',
	avatar TEXT NOT NULL DEFAULT '',
	theme TEXT NOT NULL DEFAULT 'aurora'
);
CREATE TABLE IF NOT EXISTS links (
	id INTEGER PRIMARY KEY,
	title TEXT NOT NULL,
	url TEXT NOT NULL,
	icon TEXT NOT NULL DEFAULT '',
	position INTEGER NOT NULL,
	visible INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS clicks (
	id INTEGER PRIMARY KEY,
	link_id INTEGER NOT NULL REFERENCES links(id) ON DELETE CASCADE,
	at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS clicks_link_at ON clicks(link_id, at);
`

// Open opens and migrates the database.
func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Ping checks the database connection.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

/* ---------- profile ---------- */

// Profile is the page owner.
type Profile struct {
	Name   string
	Bio    string
	Avatar string // an emoji or up to 2 letters
	Theme  string
}

// Initials returns what to show in the avatar circle.
func (p Profile) Initials() string {
	if p.Avatar != "" {
		return p.Avatar
	}
	var out []rune
	for _, w := range strings.Fields(p.Name) {
		out = append(out, []rune(strings.ToUpper(w))[0])
		if len(out) == 2 {
			break
		}
	}
	return string(out)
}

// Validate normalises and checks a profile.
func (p *Profile) Validate() error {
	p.Name = strings.TrimSpace(p.Name)
	p.Bio = strings.TrimSpace(p.Bio)
	p.Avatar = strings.TrimSpace(p.Avatar)
	switch {
	case p.Name == "" || len([]rune(p.Name)) > 60:
		return errors.New("name must be 1 to 60 characters")
	case len([]rune(p.Bio)) > 280:
		return errors.New("bio must be at most 280 characters")
	case len([]rune(p.Avatar)) > 4:
		return errors.New("avatar must be an emoji or up to 2 letters")
	case !ValidTheme(p.Theme):
		return errors.New("unknown theme")
	}
	return nil
}

// GetProfile returns the profile (a default one before setup).
func (s *Store) GetProfile(ctx context.Context) (Profile, error) {
	var p Profile
	err := s.db.QueryRowContext(ctx, `SELECT name, bio, avatar, theme FROM profile WHERE id = 1`).Scan(&p.Name, &p.Bio, &p.Avatar, &p.Theme)
	if errors.Is(err, sql.ErrNoRows) {
		return Profile{Name: "My links", Theme: "aurora"}, nil
	}
	return p, err
}

// SaveProfile validates and stores the profile.
func (s *Store) SaveProfile(ctx context.Context, p *Profile) error {
	if err := p.Validate(); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO profile (id, name, bio, avatar, theme) VALUES (1, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, bio=excluded.bio, avatar=excluded.avatar, theme=excluded.theme`,
		p.Name, p.Bio, p.Avatar, p.Theme)
	return err
}

/* ---------- links ---------- */

// Link is one button on the page.
type Link struct {
	ID       int64
	Title    string
	URL      string
	Icon     string
	Position int
	Visible  bool
	Clicks   int
	Recent   []int // clicks per day, oldest first (filled by LinksWithStats)
}

// Host is the URL's host name, for display.
func (l Link) Host() string {
	u, err := url.Parse(l.URL)
	if err != nil {
		return l.URL
	}
	return strings.TrimPrefix(u.Host, "www.")
}

// Validate normalises and checks a link.
func (l *Link) Validate() error {
	l.Title = strings.TrimSpace(l.Title)
	l.URL = strings.TrimSpace(l.URL)
	l.Icon = strings.TrimSpace(l.Icon)
	if l.Title == "" || len([]rune(l.Title)) > 80 {
		return errors.New("title must be 1 to 80 characters")
	}
	if !strings.Contains(l.URL, "://") && !strings.HasPrefix(l.URL, "mailto:") {
		l.URL = "https://" + l.URL
	}
	u, err := url.Parse(l.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "mailto") || (u.Scheme != "mailto" && u.Host == "") {
		return errors.New("URL must be a valid http(s):// or mailto: address")
	}
	if len([]rune(l.Icon)) > 4 {
		return errors.New("icon must be a single emoji")
	}
	return nil
}

// CreateLink appends a link at the end.
func (s *Store) CreateLink(ctx context.Context, l *Link) error {
	if err := l.Validate(); err != nil {
		return err
	}
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(position), -1) + 1 FROM links`).Scan(&l.Position)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO links (title, url, icon, position, visible, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		l.Title, l.URL, l.Icon, l.Position, boolInt(l.Visible), time.Now().Unix())
	if err != nil {
		return err
	}
	l.ID, err = res.LastInsertId()
	return err
}

// UpdateLink saves title, URL, icon and visibility.
func (s *Store) UpdateLink(ctx context.Context, l *Link) error {
	if err := l.Validate(); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE links SET title=?, url=?, icon=?, visible=? WHERE id=?`, l.Title, l.URL, l.Icon, boolInt(l.Visible), l.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteLink removes a link and its clicks.
func (s *Store) DeleteLink(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM links WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetLink returns one link with its total clicks.
func (s *Store) GetLink(ctx context.Context, id int64) (Link, error) {
	var l Link
	var visible int
	err := s.db.QueryRowContext(ctx, `SELECT l.id, l.title, l.url, l.icon, l.position, l.visible, (SELECT COUNT(*) FROM clicks c WHERE c.link_id = l.id)
		FROM links l WHERE l.id = ?`, id).Scan(&l.ID, &l.Title, &l.URL, &l.Icon, &l.Position, &visible, &l.Clicks)
	if errors.Is(err, sql.ErrNoRows) {
		return l, ErrNotFound
	}
	l.Visible = visible == 1
	return l, err
}

// Links returns all links in order (onlyVisible for the public page).
func (s *Store) Links(ctx context.Context, onlyVisible bool) ([]Link, error) {
	q := `SELECT l.id, l.title, l.url, l.icon, l.position, l.visible, (SELECT COUNT(*) FROM clicks c WHERE c.link_id = l.id) FROM links l`
	if onlyVisible {
		q += ` WHERE l.visible = 1`
	}
	q += ` ORDER BY l.position, l.id`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Link
	for rows.Next() {
		var l Link
		var visible int
		if err := rows.Scan(&l.ID, &l.Title, &l.URL, &l.Icon, &l.Position, &visible, &l.Clicks); err != nil {
			return nil, err
		}
		l.Visible = visible == 1
		out = append(out, l)
	}
	return out, rows.Err()
}

// LinksWithStats returns all links with clicks per day for the last `days` days.
func (s *Store) LinksWithStats(ctx context.Context, days int, now time.Time) ([]Link, error) {
	links, err := s.Links(ctx, false)
	if err != nil {
		return nil, err
	}
	start := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -(days - 1))
	rows, err := s.db.QueryContext(ctx, `SELECT link_id, at / 86400, COUNT(*) FROM clicks WHERE at >= ? GROUP BY link_id, at / 86400`, start.Unix())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	counts := map[int64]map[int64]int{}
	for rows.Next() {
		var id, day int64
		var n int
		if err := rows.Scan(&id, &day, &n); err != nil {
			return nil, err
		}
		if counts[id] == nil {
			counts[id] = map[int64]int{}
		}
		counts[id][day] = n
	}
	first := start.Unix() / 86400
	for i := range links {
		links[i].Recent = make([]int, days)
		for d := 0; d < days; d++ {
			links[i].Recent[d] = counts[links[i].ID][first+int64(d)]
		}
	}
	return links, rows.Err()
}

// Reorder sets positions from the given ID order. Unknown IDs are rejected.
func (s *Store) Reorder(ctx context.Context, ids []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var total int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM links`).Scan(&total); err != nil {
		return err
	}
	if len(ids) != total {
		return fmt.Errorf("expected %d link ids, got %d", total, len(ids))
	}
	seen := map[int64]bool{}
	for i, id := range ids {
		if seen[id] {
			return fmt.Errorf("duplicate link id %d", id)
		}
		seen[id] = true
		res, err := tx.ExecContext(ctx, `UPDATE links SET position=? WHERE id=?`, i, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("unknown link id %d", id)
		}
	}
	return tx.Commit()
}

// Move shifts a link one place up (delta -1) or down (+1).
func (s *Store) Move(ctx context.Context, id int64, delta int) error {
	links, err := s.Links(ctx, false)
	if err != nil {
		return err
	}
	ids := make([]int64, len(links))
	at := -1
	for i, l := range links {
		ids[i] = l.ID
		if l.ID == id {
			at = i
		}
	}
	if at < 0 {
		return ErrNotFound
	}
	to := at + delta
	if to < 0 || to >= len(ids) {
		return nil
	}
	ids[at], ids[to] = ids[to], ids[at]
	return s.Reorder(ctx, ids)
}

// RecordClick logs a click on a link.
func (s *Store) RecordClick(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO clicks (link_id, at) VALUES (?, ?)`, id, at.Unix())
	return err
}

// TotalClicks counts clicks since `since` across all links.
func (s *Store) TotalClicks(ctx context.Context, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM clicks WHERE at >= ?`, since.Unix()).Scan(&n)
	return n, err
}

/* ---------- users and sessions ---------- */

// Session is a logged-in admin.
type Session struct {
	Token    string
	Username string
	CSRF     string
}

var dummyHash = sync.OnceValue(func() []byte {
	h, _ := bcrypt.GenerateFromPassword([]byte("linkhub-timing-equaliser"), bcrypt.DefaultCost)
	return h
})

// CountUsers returns the number of admin accounts.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// CreateUser adds an admin account.
func (s *Store) CreateUser(ctx context.Context, username, password string) (int64, error) {
	username = strings.TrimSpace(username)
	if len(username) < 3 || len(username) > 40 {
		return 0, errors.New("username must be 3 to 40 characters")
	}
	if len(password) < 10 || len(password) > 72 {
		return 0, errors.New("password must be 10 to 72 characters")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO users (username, password_hash, created_at) VALUES (?, ?, ?)`, username, string(hash), time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Authenticate checks credentials and returns the user id.
func (s *Store) Authenticate(ctx context.Context, username, password string) (int64, error) {
	var id int64
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT id, password_hash FROM users WHERE username = ?`, strings.TrimSpace(username)).Scan(&id, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		_ = bcrypt.CompareHashAndPassword(dummyHash(), []byte(password))
		return 0, ErrBadCredentials
	}
	if err != nil {
		return 0, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return 0, ErrBadCredentials
	}
	return id, nil
}

// RandomHex returns n random bytes hex-encoded.
func RandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// CreateSession starts a session.
func (s *Store) CreateSession(ctx context.Context, userID int64, ttl time.Duration) (string, error) {
	token := RandomHex(32)
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions (token, user_id, csrf, expires_at) VALUES (?, ?, ?, ?)`,
		token, userID, RandomHex(16), time.Now().Add(ttl).Unix())
	return token, err
}

// GetSession returns a valid session.
func (s *Store) GetSession(ctx context.Context, token string) (Session, error) {
	var sess Session
	err := s.db.QueryRowContext(ctx, `SELECT s.token, u.username, s.csrf FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token = ? AND s.expires_at > ?`, token, time.Now().Unix()).Scan(&sess.Token, &sess.Username, &sess.CSRF)
	if errors.Is(err, sql.ErrNoRows) {
		return sess, ErrNotFound
	}
	return sess, err
}

// DeleteSession logs out (and drops expired sessions).
func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token = ? OR expires_at < ?`, token, time.Now().Unix())
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
