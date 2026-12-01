package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IvanowGG/linkhub/internal/store"
)

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	w.Header().Set("Content-Type", "application/json")
	if err := s.Store.Ping(ctx); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"status":"error"}`))
		return
	}
	_, _ = w.Write([]byte(`{"status":"ok","version":"` + s.Version + `"}`))
}

type publicData struct {
	Profile store.Profile
	Links   []store.Link
	Admin   bool
}

func (s *Server) public(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := s.Store.GetProfile(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	links, err := s.Store.Links(ctx, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	admin := false
	if c, err := r.Cookie(sessionCookie); err == nil {
		_, err := s.Store.GetSession(ctx, c.Value)
		admin = err == nil
	}
	s.render(w, http.StatusOK, "public.html", publicData{Profile: p, Links: links, Admin: admin && r.URL.Query().Get("preview") == ""})
}

func (s *Server) redirect(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	l, err := s.Store.GetLink(r.Context(), id)
	if err != nil || !l.Visible {
		http.NotFound(w, r)
		return
	}
	// Browser prefetches and link-preview bots should not inflate the counters.
	if r.Header.Get("Sec-Purpose") == "" && r.Header.Get("Purpose") != "prefetch" && !isBot(r.UserAgent()) {
		if err := s.Store.RecordClick(r.Context(), id, time.Now()); err != nil {
			s.Log.Error("record click", "err", err)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, l.URL, http.StatusFound)
}

func isBot(ua string) bool {
	ua = strings.ToLower(ua)
	for _, b := range []string{"bot", "crawler", "spider", "preview", "facebookexternalhit", "slurp"} {
		if strings.Contains(ua, b) {
			return true
		}
	}
	return false
}

/* ---------- setup and login ---------- */

type authData struct {
	Error    string
	Username string
	Name     string
}

func (s *Server) setupForm(w http.ResponseWriter, r *http.Request) {
	if n, _ := s.Store.CountUsers(r.Context()); n > 0 {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.render(w, http.StatusOK, "setup.html", authData{})
}

func (s *Server) setupSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if n, _ := s.Store.CountUsers(ctx); n > 0 {
		http.Error(w, "setup is already complete", http.StatusForbidden)
		return
	}
	d := authData{Username: r.PostFormValue("username"), Name: r.PostFormValue("name")}
	if r.PostFormValue("password") != r.PostFormValue("password2") {
		d.Error = "The passwords do not match."
		s.render(w, http.StatusUnprocessableEntity, "setup.html", d)
		return
	}
	profile := store.Profile{Name: d.Name, Theme: "aurora"}
	if err := profile.Validate(); err != nil {
		d.Error = capitalize(err.Error()) + "."
		s.render(w, http.StatusUnprocessableEntity, "setup.html", d)
		return
	}
	id, err := s.Store.CreateUser(ctx, d.Username, r.PostFormValue("password"))
	if err != nil {
		d.Error = capitalize(err.Error()) + "."
		s.render(w, http.StatusUnprocessableEntity, "setup.html", d)
		return
	}
	if err := s.Store.SaveProfile(ctx, &profile); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.startSession(w, r, id); err != nil {
		s.fail(w, err)
		return
	}
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

func (s *Server) loginForm(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "login.html", authData{})
}

func (s *Server) loginSubmit(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	d := authData{Username: r.PostFormValue("username")}
	if s.limiter.Blocked(ip) {
		d.Error = "Too many failed attempts. Try again in 15 minutes."
		s.render(w, http.StatusTooManyRequests, "login.html", d)
		return
	}
	id, err := s.Store.Authenticate(r.Context(), d.Username, r.PostFormValue("password"))
	if err != nil {
		s.limiter.Fail(ip)
		d.Error = "Wrong username or password."
		s.render(w, http.StatusUnauthorized, "login.html", d)
		return
	}
	if err := s.startSession(w, r, id); err != nil {
		s.fail(w, err)
		return
	}
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	_ = s.Store.DeleteSession(r.Context(), session(r).Token)
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

/* ---------- admin ---------- */

type adminData struct {
	Session      store.Session
	Profile      store.Profile
	Links        []store.Link
	Clicks7      int
	Clicks30     int
	ProfileError string
	ProfileSaved bool
	LinkError    string
	Form         store.Link
}

func (s *Server) adminData(ctx context.Context, sess store.Session) (adminData, error) {
	d := adminData{Session: sess, Form: store.Link{Visible: true}}
	var err error
	if d.Profile, err = s.Store.GetProfile(ctx); err != nil {
		return d, err
	}
	if d.Links, err = s.Store.LinksWithStats(ctx, 14, time.Now()); err != nil {
		return d, err
	}
	if d.Clicks7, err = s.Store.TotalClicks(ctx, time.Now().AddDate(0, 0, -7)); err != nil {
		return d, err
	}
	d.Clicks30, err = s.Store.TotalClicks(ctx, time.Now().AddDate(0, 0, -30))
	return d, err
}

func (s *Server) admin(w http.ResponseWriter, r *http.Request) {
	d, err := s.adminData(r.Context(), session(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, http.StatusOK, "admin.html", d)
}

func (s *Server) saveProfile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := store.Profile{Name: r.PostFormValue("name"), Bio: r.PostFormValue("bio"), Avatar: r.PostFormValue("avatar"), Theme: r.PostFormValue("theme")}
	err := s.Store.SaveProfile(ctx, &p)
	d, derr := s.adminData(ctx, session(r))
	if derr != nil {
		s.fail(w, derr)
		return
	}
	status := http.StatusOK
	if err != nil {
		d.Profile = p
		d.ProfileError = capitalize(err.Error()) + "."
		status = http.StatusUnprocessableEntity
	} else {
		d.ProfileSaved = true
		w.Header().Set("HX-Trigger", "profile-saved")
	}
	s.render(w, status, "profile_form", d)
}

func (s *Server) renderLinks(w http.ResponseWriter, r *http.Request, status int, formErr string, form store.Link) {
	d, err := s.adminData(r.Context(), session(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	d.LinkError = formErr
	if formErr != "" {
		d.Form = form
	}
	w.Header().Set("HX-Trigger", "links-changed")
	s.render(w, status, "links_panel", d)
}

func linkFromForm(r *http.Request) store.Link {
	return store.Link{Title: r.PostFormValue("title"), URL: r.PostFormValue("url"), Icon: r.PostFormValue("icon"), Visible: r.PostFormValue("visible") != "off"}
}

func (s *Server) createLink(w http.ResponseWriter, r *http.Request) {
	l := linkFromForm(r)
	l.Visible = true
	if err := s.Store.CreateLink(r.Context(), &l); err != nil {
		s.renderLinks(w, r, http.StatusUnprocessableEntity, capitalize(err.Error())+".", l)
		return
	}
	s.renderLinks(w, r, http.StatusOK, "", store.Link{})
}

func (s *Server) loadLink(w http.ResponseWriter, r *http.Request) (store.Link, bool) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return store.Link{}, false
	}
	l, err := s.Store.GetLink(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return l, false
	}
	if err != nil {
		s.fail(w, err)
		return l, false
	}
	return l, true
}

type rowData struct {
	Session store.Session
	Link    store.Link
	Error   string
	First   bool
	Last    bool
}

// rowFor returns a link with its 14-day stats and its position flags.
func (s *Server) rowFor(ctx context.Context, sess store.Session, id int64) (rowData, error) {
	links, err := s.Store.LinksWithStats(ctx, 14, time.Now())
	if err != nil {
		return rowData{}, err
	}
	for i, l := range links {
		if l.ID == id {
			return rowData{Session: sess, Link: l, First: i == 0, Last: i == len(links)-1}, nil
		}
	}
	return rowData{}, store.ErrNotFound
}

func (s *Server) linkRow(w http.ResponseWriter, r *http.Request) {
	l, ok := s.loadLink(w, r)
	if !ok {
		return
	}
	d, err := s.rowFor(r.Context(), session(r), l.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, http.StatusOK, "link_row", d)
}

func (s *Server) linkEdit(w http.ResponseWriter, r *http.Request) {
	l, ok := s.loadLink(w, r)
	if !ok {
		return
	}
	s.render(w, http.StatusOK, "link_edit", rowData{Session: session(r), Link: l})
}

func (s *Server) updateLink(w http.ResponseWriter, r *http.Request) {
	l, ok := s.loadLink(w, r)
	if !ok {
		return
	}
	upd := linkFromForm(r)
	upd.ID, upd.Visible = l.ID, l.Visible
	if err := s.Store.UpdateLink(r.Context(), &upd); err != nil {
		s.render(w, http.StatusUnprocessableEntity, "link_edit", rowData{Session: session(r), Link: upd, Error: capitalize(err.Error()) + "."})
		return
	}
	d, err := s.rowFor(r.Context(), session(r), l.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("HX-Trigger", "links-changed")
	s.render(w, http.StatusOK, "link_row", d)
}

func (s *Server) toggleLink(w http.ResponseWriter, r *http.Request) {
	l, ok := s.loadLink(w, r)
	if !ok {
		return
	}
	l.Visible = !l.Visible
	if err := s.Store.UpdateLink(r.Context(), &l); err != nil {
		s.fail(w, err)
		return
	}
	d, err := s.rowFor(r.Context(), session(r), l.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("HX-Trigger", "links-changed")
	s.render(w, http.StatusOK, "link_row", d)
}

func (s *Server) moveLink(w http.ResponseWriter, r *http.Request) {
	l, ok := s.loadLink(w, r)
	if !ok {
		return
	}
	delta := 1
	if r.URL.Query().Get("dir") == "up" {
		delta = -1
	}
	if err := s.Store.Move(r.Context(), l.ID, delta); err != nil {
		s.fail(w, err)
		return
	}
	s.renderLinks(w, r, http.StatusOK, "", store.Link{})
}

func (s *Server) deleteLink(w http.ResponseWriter, r *http.Request) {
	l, ok := s.loadLink(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteLink(r.Context(), l.ID); err != nil {
		s.fail(w, err)
		return
	}
	s.renderLinks(w, r, http.StatusOK, "", store.Link{})
}

func (s *Server) reorder(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	var ids []int64
	for _, v := range r.PostForm["id"] {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			http.Error(w, "bad id", http.StatusBadRequest)
			return
		}
		ids = append(ids, id)
	}
	if err := s.Store.Reorder(r.Context(), ids); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	s.renderLinks(w, r, http.StatusOK, "", store.Link{})
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
