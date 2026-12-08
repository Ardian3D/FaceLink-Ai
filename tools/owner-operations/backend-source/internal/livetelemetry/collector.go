// Package livetelemetry keeps bounded, process-local observations. It never reads request bodies.
package livetelemetry

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"sync"
	"time"
)

const Capacity = 256
const Retention = 5 * time.Minute
const DeviceTTL = 45 * time.Second

// Only keys in this catalog may enter the stream or snapshot.
var components = map[string]string{
	"otp_requested": "users", "otp_request_accepted": "go", "otp_limited": "go",
	"otp_dispatched": "otp", "otp_accepted": "otp", "otp_failed": "otp",
	"login": "users", "login_failed": "users", "logout": "users", "user_activity": "users",
	"class_created": "session", "class_members_changed": "session", "class_lecturers_changed": "session",
	"session_created": "session", "session_open": "session", "session_closed": "session",
	"device_online": "device", "device_standby": "device", "armed": "device",
	"upload": "go", "request_validated": "go", "camera_failed": "camera", "cv_failed": "yunet",
	"detected": "yunet", "matched": "sface", "no_face": "yunet", "multiple_faces": "yunet",
	"low_quality": "yunet", "no_match": "sface", "ambiguous": "sface",
	"committed": "sqlite", "manual_recorded": "sqlite", "duplicate": "sqlite", "session_mismatch": "sqlite", "database_failed": "sqlite",
	"push_dispatch": "fcm", "push_accepted": "fcm", "push_failed": "fcm", "push_display_requested": "fcm",
	"backend_reachable": "go", "backend_ready": "go", "sqlite_ready": "sqlite", "cv_ready": "yunet",
}

type Event struct {
	ID           string         `json:"id"`
	At           string         `json:"at"`
	Stage        string         `json:"stage"`
	Correlation  string         `json:"correlation,omitempty"`
	Session      string         `json:"session,omitempty"`
	SessionState *Session       `json:"sessionState,omitempty"`
	From         string         `json:"from,omitempty"`
	Role         string         `json:"role,omitempty"`
	Duration     *int64         `json:"durationMs,omitempty"`
	Values       *Values        `json:"values,omitempty"`
	Metrics      map[string]int `json:"metrics,omitempty"`
}

type Session struct {
	Ref                string `json:"ref"`
	StartedAt          string `json:"startedAt"`
	ExpiresAt          string `json:"expiresAt"`
	Open               bool   `json:"open"`
	RegisteredStudents *int   `json:"registeredStudents,omitempty"`
	AttendanceCount    *int   `json:"attendanceCount,omitempty"`
}

func (c *Collector) Session(raw string, started, ends time.Time, open bool) *Session {
	if raw == "" || started.IsZero() {
		return nil
	}
	return &Session{Ref: c.ref("session", raw), StartedAt: stamp(started), ExpiresAt: stamp(ends), Open: open}
}

type Values struct {
	FaceCount   *int     `json:"faceCount,omitempty"`
	JPEGBytes   *int     `json:"jpegBytes,omitempty"`
	Similarity  *float64 `json:"similarity,omitempty"`
	Threshold   *float64 `json:"threshold,omitempty"`
	LastSeenAge *int     `json:"lastSeenAgeSec,omitempty"`
}

type Observation struct {
	Stage, Scope, Reference, ClassSession, From, Role, Actor string
	Duration                                                 time.Duration
	HasDuration                                              bool
	FaceCount, JPEGBytes                                     *int
	Similarity, Threshold                                    *float64
	Heartbeat                                                bool
	Started, Ends                                            time.Time
}

type Snapshot struct {
	AsOf        string            `json:"asOf"`
	LastEventID string            `json:"lastEventId"`
	Metrics     map[string]int    `json:"metrics"`
	States      map[string]string `json:"states"`
	DeviceAge   *int              `json:"deviceLastSeenAgeSec,omitempty"`
	Session     *Session          `json:"session,omitempty"`
}

type captureKey struct{}
type captureTrace struct {
	id, session string
	observer    func(Observation)
}

func WithCapture(ctx context.Context, id, session string, observer func(Observation)) context.Context {
	if observer == nil {
		return ctx
	}
	return context.WithValue(ctx, captureKey{}, captureTrace{id, session, observer})
}
func ObserveCapture(ctx context.Context, o Observation) {
	if trace, ok := ctx.Value(captureKey{}).(captureTrace); ok {
		o.Scope, o.Reference, o.ClassSession = "capture", trace.id, trace.session
		trace.observer(o)
	}
}

type sample struct {
	event Event
	at    time.Time
	seq   uint64
}
type Collector struct {
	mu                   sync.Mutex
	secret               [32]byte
	epoch                string
	now                  func() time.Time
	ring                 [Capacity]sample
	seq                  uint64
	update               chan struct{}
	seen                 map[string]time.Time
	activityUnknownUntil time.Time
	lastDevice           time.Time
}

func New(now func() time.Time) *Collector {
	if now == nil {
		now = time.Now
	}
	c := &Collector{now: now, update: make(chan struct{}), seen: make(map[string]time.Time)}
	rand.Read(c.secret[:])
	c.epoch = hex.EncodeToString(c.secret[:6])
	// The epoch is public; the remaining entropy is the pseudonym key.
	return c
}

func (c *Collector) ref(scope, raw string) string {
	if raw == "" {
		return ""
	}
	m := hmac.New(sha256.New, c.secret[:])
	m.Write([]byte(scope))
	m.Write([]byte{0})
	m.Write([]byte(raw))
	return hex.EncodeToString(m.Sum(nil)[:16])
}

func (c *Collector) id(seq uint64) string { return c.epoch + "-" + strconv.FormatUint(seq, 10) }
func stamp(t time.Time) string            { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
func intRange(p *int, min, max int) *int {
	if p == nil || *p < min || *p > max {
		return nil
	}
	v := *p
	return &v
}
func score(p *float64) *float64 {
	if p == nil || !(*p >= -1 && *p <= 1) {
		return nil
	}
	v := *p
	return &v
}

func (c *Collector) Emit(o Observation) {
	if c == nil || components[o.Stage] == "" {
		return
	}
	now := c.now()
	ref := c.ref(o.Scope, o.Reference)
	role := map[string]string{"admin": "admin", "dosen": "lecturer", "mahasiswa": "student"}[o.Role]
	actor := c.ref("actor", o.Actor)
	event := Event{At: stamp(now), Stage: o.Stage, Correlation: ref, Session: c.ref("session", o.ClassSession), Role: role}
	switch {
	case o.Stage == "upload" && o.From == "device", o.Stage == "committed" && o.From == "go",
		o.Stage == "otp_dispatched" && o.From == "go", o.Stage == "otp_failed" && o.From == "go",
		o.Stage == "detected" && o.From == "go", o.Stage == "matched" && o.From == "yunet",
		slices.Contains([]string{"no_face", "multiple_faces", "low_quality", "cv_failed"}, o.Stage) && o.From == "go":
		event.From = o.From
	}
	if o.Stage == "session_open" || o.Stage == "session_closed" {
		event.SessionState = c.Session(o.ClassSession, o.Started, o.Ends, o.Stage == "session_open" && now.Before(o.Ends))
	}
	v := Values{FaceCount: intRange(o.FaceCount, 0, 100), JPEGBytes: intRange(o.JPEGBytes, 1, 16000000),
		Similarity: score(o.Similarity), Threshold: score(o.Threshold)}
	if o.HasDuration {
		ms := o.Duration.Milliseconds()
		if ms >= 0 && ms <= 600000 {
			event.Duration = &ms
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if o.Heartbeat {
		age := 0
		v.LastSeenAge = &age
		// Status polling refreshes the TTL on every successful authenticated request.
		// Keep the event stream quiet when a terminal is reporting the same state.
		recent := !c.lastDevice.IsZero() && now.Sub(c.lastDevice) < 10*time.Second
		c.lastDevice = now
		if recent && o.Reference == "" {
			for i := c.seq; i > 0 && c.seq-i < Capacity; i-- {
				entry := c.ring[(i-1)%Capacity]
				if entry.seq == i && entry.event.Values != nil && entry.event.Values.LastSeenAge != nil {
					if entry.event.Stage == event.Stage && now.Sub(entry.at) < 10*time.Second {
						return
					}
					break
				}
			}
		}
	}
	if v != (Values{}) {
		event.Values = &v
	}
	if actor != "" {
		c.pruneActivity(now)
		if _, known := c.seen[actor]; known || len(c.seen) < 512 {
			c.seen[actor] = now
		} else {
			c.activityUnknownUntil = now.Add(Retention)
		}
		if !now.Before(c.activityUnknownUntil) {
			event.Metrics = map[string]int{"activeUsers": len(c.seen)}
		}
	}
	c.seq++
	event.ID = c.id(c.seq)
	c.ring[(c.seq-1)%Capacity] = sample{event: event, at: now, seq: c.seq}
	close(c.update)
	c.update = make(chan struct{})
}

func (c *Collector) pruneActivity(now time.Time) {
	for key, at := range c.seen {
		if now.Sub(at) >= Retention {
			delete(c.seen, key)
		}
	}
}

// Snapshot derives transient state and cursor under the same lock.
func (c *Collector) Snapshot() Snapshot {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneActivity(now)
	s := Snapshot{AsOf: stamp(now), LastEventID: c.id(c.seq), Metrics: map[string]int{}, States: map[string]string{}}
	if !now.Before(c.activityUnknownUntil) {
		s.Metrics["activeUsers"] = len(c.seen)
	}
	if !c.lastDevice.IsZero() && now.Sub(c.lastDevice) < DeviceTTL {
		age := max(0, int(now.Sub(c.lastDevice).Seconds()))
		s.DeviceAge = &age
	}
	for i := c.seq; i > 0 && c.seq-i < Capacity; i-- {
		entry := c.ring[(i-1)%Capacity]
		if entry.seq != i || now.Sub(entry.at) >= Retention {
			break
		}
		node := components[entry.event.Stage]
		if node == "session" || node == "device" && s.DeviceAge == nil {
			continue
		}
		if _, exists := s.States[node]; !exists {
			s.States[node] = entry.event.Stage
		}
	}
	return s
}

// Read copies at most Capacity committed observations and returns a channel
// that closes on the next publish. Streams hold no collector lock while writing.
func (c *Collector) Read(cursor string) ([]Event, <-chan struct{}, bool) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(cursor) <= len(c.epoch)+1 || len(cursor) > 64 || cursor[:len(c.epoch)+1] != c.epoch+"-" {
		return nil, nil, false
	}
	seq, err := strconv.ParseUint(cursor[len(c.epoch)+1:], 10, 64)
	if err != nil || seq > c.seq || c.seq-seq > Capacity {
		return nil, nil, false
	}
	events := make([]Event, 0, c.seq-seq)
	for i := seq + 1; i <= c.seq; i++ {
		entry := c.ring[(i-1)%Capacity]
		if entry.seq != i || now.Sub(entry.at) >= Retention {
			return nil, nil, false
		}
		events = append(events, entry.event)
	}
	return events, c.update, true
}
