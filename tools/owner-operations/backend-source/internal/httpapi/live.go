package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/audit"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/auth"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/authz"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/livetelemetry"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/session"
)

const livePrefix = "/api/v1/live"
const liveHeartbeat = 10 * time.Second
const liveWriteBudget = 5 * time.Second
const liveAccessCookie = "__Secure-facelink-live"
const liveLogoutCookie = "__Secure-facelink-live-revoke"

type LiveConfig struct {
	origin    string
	collector *livetelemetry.Collector
	streams   chan struct{}
	mu        sync.Mutex
	window    time.Time
	requests  int
	operators map[string]int
}

func NewLive(origin string, now func() time.Time) (*LiveConfig, error) {
	u, err := url.Parse(origin)
	if err != nil || u == nil || u.User != nil || u.Hostname() == "" || origin != u.Scheme+"://"+u.Host {
		return nil, errors.New("invalid Live origin")
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && ip != nil && ip.IsLoopback()) {
		return nil, errors.New("Live origin requires HTTPS or an explicit loopback development origin")
	}
	return &LiveConfig{origin: origin, collector: livetelemetry.New(now), streams: make(chan struct{}, 8), operators: map[string]int{}}, nil
}

func (s Server) observe(o livetelemetry.Observation) {
	if s.Live != nil {
		s.Live.collector.Emit(o)
	}
}

// Observe is used by existing workers at the point an outcome is known.
func (l *LiveConfig) Observe(o livetelemetry.Observation) {
	if l != nil {
		l.collector.Emit(o)
	}
}

func (s Server) userActivity(r *http.Request, stage, classSession string) {
	if s.Live == nil {
		return
	}
	p, _ := PrincipalFrom(r.Context())
	s.observe(livetelemetry.Observation{Stage: stage, ClassSession: classSession, Role: string(p.Role), Actor: p.UserID})
}

func (s Server) observeSession(r *http.Request, stage string, row auth.ClassSession) {
	if s.Live == nil {
		return
	}
	p, _ := PrincipalFrom(r.Context())
	o := livetelemetry.Observation{Stage: stage, ClassSession: row.ID, Actor: p.UserID, Role: string(p.Role), Ends: row.ClosesAt}
	if row.StartedAt != nil {
		o.Started = *row.StartedAt
	}
	s.observe(o)
}

func (l *LiveConfig) allow(operator string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.window) >= time.Minute {
		l.window = now
		l.requests = 0
		clear(l.operators)
	}
	if operator == "" {
		if l.requests >= 240 {
			return false
		}
		l.requests++
		return true
	}
	if l.operators[operator] >= 60 {
		return false
	}
	l.operators[operator]++
	return true
}

func liveLimit(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", "60")
	writeErrorCode(w, r, 429, "LIVE_RATE_LIMITED", "Too many live requests. Try again shortly.")
}

func (s Server) liveGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Add("Vary", "Origin")
		h.Set("Cache-Control", "no-store, no-transform")
		h.Set("X-Content-Type-Options", "nosniff")
		if r.TLS == nil || r.Header.Get("Origin") != s.Live.origin || r.URL.RawQuery != "" {
			writeErrorCode(w, r, 403, "LIVE_ORIGIN_DENIED", "Live request denied.")
			return
		}
		h.Set("Access-Control-Allow-Origin", s.Live.origin)
		h.Set("Access-Control-Allow-Credentials", "true")
		h.Set("Access-Control-Expose-Headers", "Retry-After")
		if r.Method == http.MethodOptions {
			h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Content-Type, Last-Event-ID")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !s.Live.allow("") {
			liveLimit(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s Server) livePrincipal(ctx context.Context, r *http.Request) (authz.Principal, session.Session, error) {
	if !s.authSiap() {
		return authz.Principal{}, session.Session{}, errAuth{503, codeAuthUnavailable}
	}
	cookie, err := r.Cookie(liveAccessCookie)
	if err != nil {
		return authz.Principal{}, session.Session{}, errAuth{401, codeUnauthenticated}
	}
	sess, err := s.Sessions.Authenticate(ctx, cookie.Value)
	if err != nil {
		return authz.Principal{}, session.Session{}, errAuth{401, codeUnauthenticated}
	}
	user, err := s.Accounts.UserByID(ctx, sess.UserID)
	if err != nil || user.Status != auth.StatusActive {
		return authz.Principal{}, session.Session{}, errAuth{401, codeUnauthenticated}
	}
	if user.Role != auth.RoleAdmin {
		return authz.Principal{}, session.Session{}, errAuth{403, codeForbiddenRole}
	}
	return authz.Principal{UserID: user.ID, Role: user.Role}, sess, nil
}

func liveCookie(name, value, path string, expires time.Time) *http.Cookie {
	c := &http.Cookie{Name: name, Value: value, Path: path, Expires: expires, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	if value == "" {
		c.MaxAge = -1
	}
	return c
}

func (s Server) liveLogout(w http.ResponseWriter, r *http.Request) {
	if !s.authSiap() {
		writeErrorCode(w, r, 503, codeAuthUnavailable, "Account service unavailable.")
		return
	}
	if cookie, err := r.Cookie(liveLogoutCookie); err == nil {
		err = s.Sessions.Logout(r.Context(), cookie.Value, reqID(r))
		if err != nil && !errors.Is(err, session.ErrRefreshInvalid) {
			writeErrorCode(w, r, 503, "LIVE_LOGOUT_FAILED", "Could not sign out. Try again.")
			return
		}
		if err == nil {
			s.observe(livetelemetry.Observation{Stage: "logout", Role: "admin"})
		}
	}
	http.SetCookie(w, liveCookie(liveAccessCookie, "", livePrefix, time.Unix(1, 0)))
	http.SetCookie(w, liveCookie(liveLogoutCookie, "", livePrefix+"/logout", time.Unix(1, 0)))
	w.WriteHeader(http.StatusNoContent)
}

func (s Server) liveAdmin(w http.ResponseWriter, r *http.Request) (session.Session, bool) {
	p, sess, err := s.livePrincipal(r.Context(), r)
	if err != nil {
		writeAuthFailure(w, r, err)
		return sess, false
	}
	if !s.Live.allow(p.UserID) {
		liveLimit(w, r)
		return sess, false
	}
	return sess, true
}

func (s Server) liveStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.liveAdmin(w, r); !ok {
		return
	}
	view := s.Live.collector.Snapshot()
	view.States["go"] = "backend_reachable"
	if s.DB != nil {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if err := s.DB.Ping(ctx); err == nil {
			if mode, err := s.DB.JournalMode(ctx); err == nil && mode == "wal" {
				if _, exists := view.States["sqlite"]; !exists {
					view.States["sqlite"] = "sqlite_ready"
				}
				if !s.Migrations.AppliedPending() {
					view.States["go"] = "backend_ready"
				}
			}
		}
		now := audit.FormatWaktu(s.waktuSekarang())
		for _, metric := range []struct {
			key, query string
			args       []any
		}{
			{"registeredUsers", "SELECT count(*) FROM users", nil},
			{"authenticatedSessions", "SELECT count(*) FROM session_tokens WHERE revoked_at IS NULL AND access_expires_at>? AND absolute_expires_at>?", []any{now, now}},
			{"activeSessions", "SELECT count(*) FROM attendance_sessions WHERE status='open' AND closes_at>?", []any{now}},
			{"attendanceRecorded", "SELECT count(*) FROM attendance_records", nil},
		} {
			var count int
			if err := s.DB.QueryRowContext(ctx, metric.query, metric.args...).Scan(&count); err == nil {
				view.Metrics[metric.key] = count
			}
		}
		if view.Metrics["activeSessions"] == 1 {
			var id, started, ends string
			var members, attendance int
			err := s.DB.QueryRowContext(ctx, `SELECT s.id,s.started_at,s.closes_at,
				(SELECT count(*) FROM class_memberships m JOIN people p ON p.id=m.person_id
				 WHERE m.class_id=s.class_id AND m.left_at IS NULL AND p.status='active'),
				(SELECT count(*) FROM attendance_records a WHERE a.session_id=s.id)
				FROM attendance_sessions s WHERE s.status='open' AND s.closes_at>? LIMIT 1`, now).Scan(&id, &started, &ends, &members, &attendance)
			if err == nil {
				startedAt, startErr := time.Parse(time.RFC3339Nano, started)
				endsAt, endErr := time.Parse(time.RFC3339Nano, ends)
				if startErr == nil && endErr == nil {
					view.Session = s.Live.collector.Session(id, startedAt, endsAt, true)
					view.Session.RegisteredStudents, view.Session.AttendanceCount = &members, &attendance
					view.States["session"] = "session_open"
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				delete(view.Metrics, "activeSessions")
			}
		}
	}
	writeJSON(w, 200, view)
}

func (s Server) liveEvents(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.liveAdmin(w, r)
	if !ok {
		return
	}
	select {
	case s.Live.streams <- struct{}{}:
		defer func() { <-s.Live.streams }()
	default:
		liveLimit(w, r)
		return
	}
	cursor := r.Header.Get("Last-Event-ID")
	if cursor == "" {
		cursor = s.Live.collector.Snapshot().LastEventID
	}
	events, changed, ok := s.Live.collector.Read(cursor)
	if !ok {
		writeErrorCode(w, r, 409, "LIVE_CURSOR_EXPIRED", "Reload the live snapshot.")
		return
	}
	ttl := min(time.Minute, sess.AccessExpiresAt.Sub(s.waktuSekarang()))
	if ttl <= 0 {
		writeAuthFailure(w, r, errAuth{401, codeTokenExpired})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), ttl)
	defer cancel()
	ctl := http.NewResponseController(w)
	deadline, _ := ctx.Deadline()
	setDeadline := func(budget time.Duration) bool {
		limit := time.Now().Add(budget)
		if deadline.Before(limit) {
			limit = deadline
		}
		return ctl.SetWriteDeadline(limit) == nil
	}
	if !setDeadline(liveWriteBudget) {
		writeErrorCode(w, r, 503, "LIVE_STREAM_UNAVAILABLE", "Streaming is unavailable.")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("X-Accel-Buffering", "no")
	send := func(frame string) bool {
		if ctx.Err() != nil {
			return false
		}
		if !setDeadline(liveWriteBudget) {
			return false
		}
		_, err := fmt.Fprint(w, frame)
		// Keep the next heartbeat within the deadline, including on HTTP/2
		// where an expired deadline can reset an otherwise idle stream.
		return err == nil && ctl.Flush() == nil && setDeadline(liveHeartbeat+liveWriteBudget)
	}
	if !send(": connected\n\n") {
		return
	}
	heartbeat := time.NewTicker(liveHeartbeat)
	defer heartbeat.Stop()
	recheck := time.Now().Add(liveHeartbeat)
	authorized := func() bool {
		check, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		_, _, err := s.livePrincipal(check, r)
		recheck = time.Now().Add(liveHeartbeat)
		return err == nil
	}
	for {
		for _, e := range events {
			if (e.Stage == "logout" || !time.Now().Before(recheck)) && !authorized() {
				return
			}
			body, err := json.Marshal(e)
			if err != nil || !send("event: telemetry\nid: "+e.ID+"\ndata: "+string(body)+"\n\n") {
				return
			}
			cursor = e.ID
		}
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			if !authorized() || !send(": heartbeat\n\n") {
				return
			}
		case <-changed:
			events, changed, ok = s.Live.collector.Read(cursor)
			if !ok {
				return
			}
			continue
		}
		events, changed, ok = s.Live.collector.Read(cursor)
		if !ok {
			return
		}
	}
}

func (s Server) liveRouter(core http.Handler) http.Handler {
	stream := s.liveGate(recoverer(s)(http.HandlerFunc(s.liveEvents)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == livePrefix+"/events" && (r.Method == http.MethodGet || r.Method == http.MethodOptions) {
			stream.ServeHTTP(w, r)
			return
		}
		core.ServeHTTP(w, r)
	})
}

func isLivePath(path string) bool { return strings.HasPrefix(path, livePrefix+"/") }
