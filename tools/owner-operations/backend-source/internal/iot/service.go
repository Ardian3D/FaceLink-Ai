// Package iot provides explicitly injected nonhuman camera ingress. Optional
// synthetic roster attendance is decided by the auth domain, never the device.
// No production server enables this service.
package iot

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/scanapproval"
	"log"
	"math"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/audit"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/clock"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollment"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/livetelemetry"
)

const MaxJPEG = 256 * 1024
const ChallengeTTL = 30 * time.Second
const maxDevices = 16

type Error struct {
	Code   string
	Status int
}

func (e *Error) Error() string           { return e.Code }
func fail(code string, status int) error { return &Error{code, status} }

type Device struct {
	ID       string  `json:"id"`
	Label    string  `json:"display_name"`
	Status   string  `json:"status"`
	LastSeen *string `json:"last_seen_at"`
}
type Credential struct {
	Device
	Token string `json:"device_token"`
}
type Ticket struct {
	ID   string
	hash string
}
type Challenge struct {
	PilotID      string `json:"pilot_id,omitempty"`
	NoticeDigest string `json:"notice_digest,omitempty"`
	DataClass    string `json:"data_class,omitempty"`
	ID           string `json:"challenge_id"`
	Nonce        string `json:"nonce"`
	Expires      string `json:"expires_at"`
	Session      string `json:"session_id"`
	MaxBytes     int    `json:"max_bytes"`
}
type Outcome struct {
	State         string `json:"state"`
	Code          string `json:"outcome"`
	Decision      string `json:"decision"`
	SyntheticOnly bool   `json:"synthetic_only"`
}
type entry struct {
	parts                    *uploadParts
	id, hash, session, class string
	nonce                    [32]byte
	deadline                 time.Time
	claimed                  bool
	result                   *Outcome
}
type bucket struct {
	start time.Time
	count int
}
type PilotScope interface {
	AdmitTx(context.Context, *sql.Conn, string, string, string, string) error
	Metadata() (string, string, string)
}

type Service struct {
	pilotScope      PilotScope
	db              *database.DB
	clk             clock.Clock
	processor       enrollment.Processor
	mu              sync.Mutex
	entries         map[string]*entry
	rates           map[string]bucket
	ips             map[string]bucket
	slot            chan struct{}
	attendance      AttendanceRecorder
	automaticScan   bool
	physicalFixture *scanapproval.Broker
	observe         func(livetelemetry.Observation)
}

// SetTelemetry is applied at startup before the HTTP listener opens.
func (s *Service) SetTelemetry(observe func(livetelemetry.Observation)) { s.observe = observe }

type AttendanceRecorder interface {
	DeviceRecognitionAvailable() bool
	RecordDeviceAttendanceTx(context.Context, *sql.Conn, string, string, string, enrollment.ProcessingResult) (string, error)
}

// Explicit startup-only opt-in. Existing diagnostics remain no_attendance.
func (s *Service) EnableSyntheticAttendance(recorder AttendanceRecorder) error {
	if recorder == nil || !recorder.DeviceRecognitionAvailable() || !s.processor.Manifest().SyntheticOnly {
		return fail("IOT_UNAVAILABLE", 503)
	}
	s.attendance = recorder
	return nil
}

func New(db *database.DB, clk clock.Clock, p enrollment.Processor) (*Service, error) {
	if db == nil || clk == nil || p == nil || !p.Manifest().SyntheticOnly {
		return nil, fail("IOT_UNAVAILABLE", 503)
	}
	return &Service{db: db, clk: clk, processor: p, entries: map[string]*entry{}, rates: map[string]bucket{}, ips: map[string]bucket{}, slot: make(chan struct{}, 1)}, nil
}
func digest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func secret() (string, error) {
	b := make([]byte, 32)
	defer clear(b)
	if _, err := rand.Read(b); err != nil {
		return "", fail("IOT_UNAVAILABLE", 503)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
func (s *Service) tx(ctx context.Context, fn func(*sql.Conn) error) error {
	c, e := s.db.Conn(ctx)
	if e != nil {
		return e
	}
	defer c.Close()
	if _, e = c.ExecContext(ctx, "BEGIN IMMEDIATE"); e != nil {
		return e
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_, _ = c.ExecContext(cleanup, "ROLLBACK")
	}()
	if e = fn(c); e != nil {
		return e
	}
	_, e = c.ExecContext(ctx, "COMMIT")
	return e
}
func (s *Service) admin(ctx context.Context, c *sql.Conn, id string) error {
	var n int
	if err := c.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE id=? AND role='admin' AND status='active'", id).Scan(&n); err != nil {
		return err
	}
	if n != 1 {
		return fail("FORBIDDEN_ROLE", 403)
	}
	return nil
}
func (s *Service) event(ctx context.Context, c audit.Execer, actor, actorID, action, id, code string) error {
	return audit.NewWriter(c, s.clk).Record(ctx, audit.Event{ActorType: audit.ActorType(actor), ActorID: actorID, Action: action, EntityType: "device", EntityID: id, Result: audit.ResultSuccess, Metadata: map[string]string{"reason_code": code}})
}

// Registry uses the existing devices schema and a dedicated IOT01 namespace.
// Tokens are returned once; only their SHA256 is persisted. No schema migration.
func (s *Service) Create(ctx context.Context, actor, label string) (Credential, error) {
	label = strings.TrimSpace(label)
	if label == "" || len([]rune(label)) > 80 || strings.IndexFunc(label, unicode.IsControl) >= 0 {
		return Credential{}, fail("VALIDATION_FAILED", 400)
	}
	token, e := secret()
	if e != nil {
		return Credential{}, e
	}
	d := Device{ID: ids.New(), Label: label, Status: "active"}
	e = s.tx(ctx, func(c *sql.Conn) error {
		if e := s.admin(ctx, c, actor); e != nil {
			return e
		}
		var n int
		if e := c.QueryRowContext(ctx, "SELECT count(*) FROM devices WHERE device_code LIKE 'IOT01-%'").Scan(&n); e != nil {
			return e
		}
		if n >= maxDevices {
			return fail("DEVICE_LIMIT", 409)
		}
		if _, e := c.ExecContext(ctx, "INSERT INTO devices(id,device_code,label,token_hash) VALUES(?,?,?,?)", d.ID, "IOT01-"+d.ID, label, digest(token)); e != nil {
			return e
		}
		return s.event(ctx, c, "user", actor, "device.created", d.ID, "NONHUMAN_DIAGNOSTIC")
	})
	if e != nil {
		return Credential{}, e
	}
	return Credential{Device: d, Token: token}, nil
}
func (s *Service) List(ctx context.Context, actor string) ([]Device, error) {
	out := []Device{}
	e := s.tx(ctx, func(c *sql.Conn) error {
		if e := s.admin(ctx, c, actor); e != nil {
			return e
		}
		rows, e := c.QueryContext(ctx, "SELECT id,COALESCE(label,''),status,last_seen_at FROM devices WHERE device_code LIKE 'IOT01-%' ORDER BY id")
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var d Device
			if e = rows.Scan(&d.ID, &d.Label, &d.Status, &d.LastSeen); e != nil {
				return e
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, e
}
func (s *Service) Change(ctx context.Context, actor, id string, revoke bool) (string, error) {
	token, e := secret()
	if e != nil {
		return "", e
	}
	e = s.tx(ctx, func(c *sql.Conn) error {
		if e := s.admin(ctx, c, actor); e != nil {
			return e
		}
		var status string
		if e := c.QueryRowContext(ctx, "SELECT status FROM devices WHERE id=? AND device_code LIKE 'IOT01-%'", id).Scan(&status); errors.Is(e, sql.ErrNoRows) {
			return fail("NOT_FOUND", 404)
		} else if e != nil {
			return e
		}
		if status != "active" {
			return fail("DEVICE_REVOKED", 403)
		}
		if revoke {
			var open int
			if e := c.QueryRowContext(ctx, "SELECT count(*) FROM attendance_sessions WHERE device_id=? AND status='open'", id).Scan(&open); e != nil {
				return e
			}
			if open != 0 {
				return fail("DEVICE_BUSY", 409)
			}
		}
		action := "device.token_rotated"
		query := "UPDATE devices SET token_hash=?,updated_at=? WHERE id=?"
		value := digest(token)
		if revoke {
			action = "device.revoked"
			query = "UPDATE devices SET token_hash=?,updated_at=?,revoked_at=?,status='revoked' WHERE id=?"
			if _, e := c.ExecContext(ctx, query, "", stamp(s.clk.Now()), stamp(s.clk.Now()), id); e != nil {
				return e
			}
		} else {
			if _, e := c.ExecContext(ctx, query, value, stamp(s.clk.Now()), id); e != nil {
				return e
			}
		}
		return s.event(ctx, c, "user", actor, action, id, "NONHUMAN_DIAGNOSTIC")
	})
	if e != nil {
		return "", e
	}
	if revoke {
		return "", nil
	}
	return token, nil
}
func (s *Service) Authenticate(ctx context.Context, id, token string) (Ticket, error) {
	if s.processor == nil {
		return Ticket{}, fail("PILOT_DISABLED", 503)
	}
	if len(token) != 43 {
		return Ticket{}, fail("DEVICE_AUTH_INVALID", 401)
	}
	var hash string
	e := s.db.QueryRowContext(ctx, "SELECT token_hash FROM devices WHERE id=? AND status='active' AND revoked_at IS NULL AND device_code LIKE 'IOT01-%'", id).Scan(&hash)
	if e != nil {
		if errors.Is(e, sql.ErrNoRows) {
			return Ticket{}, fail("DEVICE_AUTH_INVALID", 401)
		}
		return Ticket{}, e
	}
	actual := digest(token)
	if subtle.ConstantTimeCompare([]byte(actual), []byte(hash)) != 1 {
		return Ticket{}, fail("DEVICE_AUTH_INVALID", 401)
	}
	return Ticket{id, hash}, nil
}
func (s *Service) scope(ctx context.Context, c *sql.Conn, t Ticket) (string, string, error) {
	var hash string
	e := c.QueryRowContext(ctx, "SELECT token_hash FROM devices WHERE id=? AND status='active' AND revoked_at IS NULL AND device_code LIKE 'IOT01-%'", t.ID).Scan(&hash)
	if errors.Is(e, sql.ErrNoRows) {
		return "", "", fail("DEVICE_AUTH_INVALID", 401)
	}
	if e != nil {
		return "", "", e
	}
	if t.hash == "" || subtle.ConstantTimeCompare([]byte(hash), []byte(t.hash)) != 1 {
		return "", "", fail("DEVICE_AUTH_INVALID", 401)
	}
	var id, class, closes string
	e = c.QueryRowContext(ctx, `SELECT s.id,s.class_id,s.closes_at FROM attendance_sessions s JOIN classes c ON c.id=s.class_id WHERE s.device_id=? AND s.status='open' AND c.deleted_at IS NULL`, t.ID).Scan(&id, &class, &closes)
	if errors.Is(e, sql.ErrNoRows) {
		return "", "", fail("DEVICE_SESSION_UNAVAILABLE", 409)
	}
	if e != nil {
		return "", "", e
	}
	end, e := time.Parse(time.RFC3339Nano, closes)
	if e != nil || !s.clk.Now().Before(end) {
		return "", "", fail("DEVICE_SESSION_UNAVAILABLE", 409)
	}
	if s.pilotScope != nil {
		if e := s.pilotScope.AdmitTx(ctx, c, t.ID, id, class, ""); e != nil {
			return "", "", fail("PILOT_NOT_ADMITTED", 403)
		}
	}
	return id, class, nil
}
func (s *Service) AllowIP(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clk.Now()
	for key, b := range s.ips {
		if now.Sub(b.start) >= time.Minute {
			delete(s.ips, key)
		}
	}
	b := s.ips[ip]
	if b.start.IsZero() {
		if len(s.ips) >= 128 {
			return false
		}
		b.start = now
	}
	if b.count >= 60 {
		return false
	}
	b.count++
	s.ips[ip] = b
	return true
}

// EnableAutomaticScan is startup-only and accepts only the scoped, hash-pinned
// nonhuman runtime. The regular and human paths retain the existing limits.
func (s *Service) EnableAutomaticScan() error {
	_, _, mode := s.PilotMetadata()
	if s.pilotScope == nil || mode != "OFFLINE_SCOPED_FIXTURE" {
		return fail("SCAN_MODE_NOT_AVAILABLE", 403)
	}
	s.automaticScan = true
	return nil
}

// ScanOpen uses the same authenticated terminal, class and open-session scope
// as Challenge. Readiness never admits any image or reserves a challenge.
func (s *Service) EnablePhysicalFixture(b *scanapproval.Broker) error {
	scope, _, mode := s.PilotMetadata()
	if !s.automaticScan || b == nil || mode != "OFFLINE_SCOPED_FIXTURE" || scope != b.Scope {
		return fail("SCAN_MODE_NOT_AVAILABLE", 403)
	}
	s.physicalFixture = b
	return nil
}

func (s *Service) ScanOpen(ctx context.Context, t Ticket) (bool, error) {
	if !s.automaticScan {
		return false, fail("NOT_FOUND", 404)
	}
	err := s.tx(ctx, func(c *sql.Conn) error {
		_, _, err := s.scope(ctx, c, t)
		return err
	})
	var state *Error
	if errors.As(err, &state) && state.Code == "DEVICE_SESSION_UNAVAILABLE" {
		return false, nil
	}
	return err == nil, err
}

func (s *Service) Challenge(ctx context.Context, t Ticket) (Challenge, error) {
	var session, class string
	e := s.tx(ctx, func(c *sql.Conn) error { var e error; session, class, e = s.scope(ctx, c, t); return e })
	if e != nil {
		return Challenge{}, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clk.Now()
	b := s.rates[t.ID]
	if now.Sub(b.start) >= time.Minute || b.start.IsZero() {
		b = bucket{start: now}
	}
	limit := 6
	if s.automaticScan {
		limit = 24
	}
	if b.count >= limit {
		return Challenge{}, fail("RATE_LIMITED", 429)
	}
	if old := s.entries[t.ID]; old != nil {
		if !s.automaticScan && now.Before(old.deadline.Add(time.Minute)) {
			return Challenge{}, fail("CAPTURE_OUTSTANDING", 409)
		}
		if s.automaticScan {
			if old.result == nil && (old.claimed || now.Before(old.deadline)) {
				return Challenge{}, fail("CAPTURE_OUTSTANDING", 409)
			}
			if now.Before(old.deadline.Add(-ChallengeTTL + 2*time.Second)) {
				return Challenge{}, fail("RATE_LIMITED", 429)
			}
		}
	}
	nonce, e := secret()
	if e != nil {
		return Challenge{}, e
	}
	id := ids.New()
	end := now.Add(ChallengeTTL)
	s.entries[t.ID] = &entry{id: id, hash: t.hash, session: session, class: class, nonce: sha256.Sum256([]byte(nonce)), deadline: end}
	b.count++
	s.rates[t.ID] = b
	pilot, notice, mode := s.PilotMetadata()
	return Challenge{ID: id, Nonce: nonce, Expires: stamp(end), Session: session, MaxBytes: MaxJPEG, PilotID: pilot, NoticeDigest: notice, DataClass: mode}, nil
}

// claim consumes the nonce before validation/inference. A failed/malformed upload
// cannot reuse it. Restart discards all challenges rather than accepting replay.
func (s *Service) claim(t Ticket, id, nonce string) (*entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[t.ID]
	h := sha256.Sum256([]byte(nonce))
	if e == nil || e.id != id || e.hash != t.hash || len(nonce) != 43 || subtle.ConstantTimeCompare(h[:], e.nonce[:]) != 1 {
		return nil, fail("CHALLENGE_INVALID", 401)
	}
	if !s.clk.Now().Before(e.deadline) {
		return nil, fail("CHALLENGE_EXPIRED", 409)
	}
	if e.claimed {
		return nil, fail("CHALLENGE_REPLAY", 409)
	}
	e.claimed = true
	if e.parts != nil {
		clear(e.parts.data)
		e.parts = nil
	}
	return e, nil
}
func (s *Service) Status(ctx context.Context, t Ticket, id string) (Outcome, error) {
	var session, class string
	if e := s.tx(ctx, func(c *sql.Conn) error { var e error; session, class, e = s.scope(ctx, c, t); return e }); e != nil {
		return Outcome{}, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[t.ID]
	if e == nil || e.id != id || e.hash != t.hash || !s.clk.Now().Before(e.deadline.Add(time.Minute)) {
		return Outcome{}, fail("NOT_FOUND", 404)
	}
	if e.session != session || e.class != class {
		return Outcome{}, fail("DEVICE_SESSION_MISMATCH", 409)
	}
	if e.result != nil {
		return *e.result, nil
	}
	state := "WAITING"
	if e.claimed {
		state = "PROCESSING"
	}
	return Outcome{state, "NOT_COMPLETED", "no_attendance", s.processor.Manifest().SyntheticOnly}, nil
}
func (s *Service) Capture(ctx context.Context, t Ticket, id, nonce string, jpeg []byte) (out Outcome, err error) {
	e, err := s.claim(t, id, nonce)
	if err != nil {
		return out, err
	}
	return s.captureClaimed(ctx, t, id, e, jpeg)
}
func (s *Service) captureClaimed(ctx context.Context, t Ticket, id string, e *entry, jpeg []byte) (out Outcome, err error) {
	out = Outcome{"COMPLETE", "PROCESSING_FAILED", "no_attendance", s.processor.Manifest().SyntheticOnly}
	started := time.Now()
	note := func(o livetelemetry.Observation) {
		if s.observe == nil {
			return
		}
		o.Scope, o.Reference, o.ClassSession = "capture", id, e.session
		s.observe(o)
	}
	defer func() {
		if err == nil {
			switch out.Decision {
			case "attendance_recorded":
				note(livetelemetry.Observation{Stage: "committed", From: "go"})
			case "already_recorded":
				note(livetelemetry.Observation{Stage: "duplicate"})
			}
			return
		}
		stage := "camera_failed"
		switch out.Code {
		case "NO_FACE":
			stage = "no_face"
		case "MULTIPLE_FACES":
			stage = "multiple_faces"
		case "LOW_QUALITY", "FACE_TOO_SMALL":
			stage = "low_quality"
		case "DEVICE_SESSION_MISMATCH":
			stage = "session_mismatch"
		case "ATTENDANCE_UNAVAILABLE":
			stage = "database_failed"
		case "AI_ENGINE_TIMEOUT", "MODEL_UNAVAILABLE", "INFERENCE_FAILED", "INVALID_RESULT":
			stage = "cv_failed"
		}
		note(livetelemetry.Observation{Stage: stage, From: "go", Duration: time.Since(started), HasDuration: true})
	}()
	defer func() { s.mu.Lock(); defer s.mu.Unlock(); copy := out; e.result = &copy }()
	check := func(c *sql.Conn) error {
		session, class, err := s.scope(ctx, c, t)
		if err != nil {
			return err
		}
		if session != e.session || class != e.class {
			return fail("DEVICE_SESSION_MISMATCH", 409)
		}
		return nil
	}
	if err = s.tx(ctx, check); err != nil {
		var state *Error
		if errors.As(err, &state) {
			out.Code = state.Code
		}
		return out, err
	}
	if len(jpeg) == 0 || len(jpeg) > MaxJPEG {
		out.Code = "IMAGE_TOO_LARGE"
		return out, fail(out.Code, 413)
	}
	select {
	case s.slot <- struct{}{}:
		defer func() { <-s.slot }()
	default:
		out.Code = "PROCESSOR_BUSY"
		return out, fail(out.Code, 429)
	}
	size := len(jpeg)
	note(livetelemetry.Observation{Stage: "upload", From: "device", JPEGBytes: &size, Heartbeat: true})
	note(livetelemetry.Observation{Stage: "request_validated"})
	canonical, width, height, err := enrollmentsecure.NormalizeJPEG(jpeg)
	if err != nil {
		out.Code = "INVALID_IMAGE"
		return out, fail(out.Code, 422)
	}
	defer clear(canonical)
	if s.physicalFixture != nil {
		log.Printf("capture_ingress challenge=%s session=%s canonical_sha256=%x width=%d height=%d jpeg_bytes=%d", id, e.session, sha256.Sum256(canonical), width, height, len(jpeg))
		defer func() {
			log.Printf("capture_outcome challenge=%s session=%s code=%s decision=%s transaction_ok=%t", id, e.session, out.Code, out.Decision, err == nil)
		}()
		scope, _, _ := s.PilotMetadata()
		ctx, _, err = s.physicalFixture.Await(ctx, scanapproval.Binding{Phase: scanapproval.Attendance, Scope: scope, Device: t.ID, Session: e.session, Challenge: id}, jpeg, canonical, e.deadline)
		if err != nil {
			out.Code = "PHYSICAL_FRAME_NOT_APPROVED"
			return out, fail(out.Code, 422)
		}
		if err = s.tx(ctx, check); err != nil {
			return out, err
		}
	}
	processCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	inferenceStart := time.Now()
	result, processErr := s.processor.Process(processCtx, canonical)
	if g, ok := scanapproval.FromContext(ctx); ok && g.Phase == scanapproval.Attendance {
		code := "OK"
		var pe *enrollment.ProcessingError
		if errors.As(processErr, &pe) {
			code = pe.Code
		} else if processErr != nil {
			code = "PROCESS_ERROR"
		}
		log.Printf("capture_processor challenge=%s code=%s duration_ms=%d", id, code, time.Since(inferenceStart).Milliseconds())
	}
	defer clear(result.Embedding)
	if processCtx.Err() != nil {
		out.Code = "AI_ENGINE_TIMEOUT"
		return out, fail(out.Code, 503)
	}
	if processErr != nil {
		var pe *enrollment.ProcessingError
		if errors.As(processErr, &pe) {
			switch pe.Code {
			case "NO_FACE", "MULTIPLE_FACES", "LOW_QUALITY", "FACE_TOO_SMALL", "INVALID_IMAGE", "MODEL_UNAVAILABLE", "INFERENCE_FAILED":
				out.Code = pe.Code
			default:
				out.Code = "INFERENCE_FAILED"
			}
		} else {
			out.Code = "INFERENCE_FAILED"
		}
		status := 422
		if out.Code == "MODEL_UNAVAILABLE" || out.Code == "INFERENCE_FAILED" {
			status = 503
		}
		return out, fail(out.Code, status)
	}
	if result.Manifest != s.processor.Manifest() || (!result.Manifest.SyntheticOnly && s.pilotScope == nil) || result.FaceCount != 1 || len(result.Embedding) != 128 {
		out.Code = "INVALID_RESULT"
		return out, fail(out.Code, 503)
	}
	var norm float64
	for _, v := range result.Embedding {
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			out.Code = "INVALID_RESULT"
			return out, fail(out.Code, 503)
		}
		norm += f * f
	}
	if math.Abs(math.Sqrt(norm)-1) > 1e-5 {
		out.Code = "INVALID_RESULT"
		return out, fail(out.Code, 503)
	}
	note(livetelemetry.Observation{Stage: "detected", From: "go", FaceCount: &result.FaceCount, Duration: time.Since(inferenceStart), HasDuration: true})
	ctx = livetelemetry.WithCapture(ctx, id, e.session, s.observe)
	err = s.tx(ctx, func(c *sql.Conn) error {
		if err := check(c); err != nil {
			return err
		}
		if s.attendance != nil {
			decision, err := s.attendance.RecordDeviceAttendanceTx(ctx, c, t.ID, e.session, e.class, result)
			if err != nil {
				return fail("ATTENDANCE_UNAVAILABLE", 503)
			}
			out.Decision = decision
		}
		if _, err := c.ExecContext(ctx, "UPDATE devices SET last_seen_at=?,updated_at=? WHERE id=?", stamp(s.clk.Now()), stamp(s.clk.Now()), t.ID); err != nil {
			return err
		}
		reason := "NONHUMAN_EXTRACTION_ONLY"
		if s.attendance != nil {
			reason = "SYNTHETIC_ROSTER_ATTENDANCE"
		}
		return s.event(ctx, c, "device", t.ID, "device.capture.processed", t.ID, reason)
	})
	if err != nil {
		out.Decision = "no_attendance" // Never advertise a rolled-back decision.
		var state *Error
		if errors.As(err, &state) {
			out.Code = state.Code
		}
		return out, err
	}
	out.Code = "EXTRACTED"
	return out, nil
}

// NewPilot preserves the ordinary synthetic constructor; this distinct entry
// requires a server-injected scope at every challenge and commit boundary.
func NewPilot(db *database.DB, clk clock.Clock, p enrollment.Processor, scope PilotScope) (*Service, error) {
	if db == nil || clk == nil || p == nil || scope == nil || p.Manifest().SyntheticOnly || p.Manifest().PipelineRevision != "pilot-native-v1" {
		return nil, fail("PILOT_DISABLED", 503)
	}
	return &Service{db: db, clk: clk, processor: p, pilotScope: scope, entries: map[string]*entry{}, rates: map[string]bucket{}, ips: map[string]bucket{}, slot: make(chan struct{}, 1)}, nil
}
func (s *Service) EnablePilotAttendance(r AttendanceRecorder) error {
	if s == nil || s.pilotScope == nil || r == nil || !r.DeviceRecognitionAvailable() {
		return fail("PILOT_DISABLED", 503)
	}
	s.attendance = r
	return nil
}
func (s *Service) PilotMetadata() (string, string, string) {
	if s == nil || s.pilotScope == nil {
		return "", "", ""
	}
	return s.pilotScope.Metadata()
}

const ChunkSize = 1536
const ChunkMax = 32 * 1024

type uploadParts struct {
	data     []byte
	total    int
	expected [32]byte
}

// Use the original challenge and binding. The caller must hold s.mu.
func (s *Service) chunkEntry(t Ticket, id, nonce, session, class string) (*entry, error) {
	e := s.entries[t.ID]
	h := sha256.Sum256([]byte(nonce))
	if e == nil || e.id != id || e.hash != t.hash || len(nonce) != 43 || subtle.ConstantTimeCompare(h[:], e.nonce[:]) != 1 {
		return nil, fail("CHALLENGE_INVALID", 401)
	}
	if e.session != session || e.class != class {
		return nil, fail("DEVICE_SESSION_MISMATCH", 409)
	}
	if e.claimed {
		return nil, fail("CHALLENGE_REPLAY", 409)
	}
	if !s.clk.Now().Before(e.deadline) {
		return nil, fail("CHALLENGE_EXPIRED", 409)
	}
	return e, nil
}

func (s *Service) chunkScope(ctx context.Context, t Ticket) (session, class string, err error) {
	_, _, mode := s.PilotMetadata()
	if mode != "OFFLINE_SCOPED_FIXTURE" || s.physicalFixture == nil {
		return "", "", fail("CHUNK_UPLOAD_DISABLED", 403)
	}
	err = s.tx(ctx, func(c *sql.Conn) error { var e error; session, class, e = s.scope(ctx, c, t); return e })
	return
}

func (s *Service) StoreChunk(ctx context.Context, t Ticket, id, nonce string, offset, total int, digest [32]byte, body []byte) (int, error) {
	if total <= 0 || total > ChunkMax || offset < 0 || offset >= total ||
		offset%ChunkSize != 0 || len(body) != min(ChunkSize, total-offset) {
		return 0, fail("CHUNK_RANGE_INVALID", 400)
	}
	session, class, err := s.chunkScope(ctx, t)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, err := s.chunkEntry(t, id, nonce, session, class)
	if err != nil {
		return 0, err
	}
	if e.parts == nil {
		if offset != 0 {
			return 0, fail("CHUNK_OFFSET_INVALID", 409)
		}
		e.parts = &uploadParts{data: make([]byte, 0, total), total: total, expected: digest}
		time.AfterFunc(e.deadline.Sub(s.clk.Now()), func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			// Capture owns the independent assembled copy and clears it separately.
			if e.parts != nil {
				clear(e.parts.data)
				e.parts = nil
			}
		})
	}
	p := e.parts
	if p.total != total || p.expected != digest || offset > len(p.data) {
		return 0, fail("CHUNK_CONFLICT", 409)
	}
	if offset < len(p.data) {
		if offset+len(body) > len(p.data) || subtle.ConstantTimeCompare(p.data[offset:offset+len(body)], body) != 1 {
			return 0, fail("CHUNK_CONFLICT", 409)
		}
	} else {
		p.data = append(p.data, body...)
	}
	return len(p.data), nil
}

func (s *Service) FinishChunks(ctx context.Context, t Ticket, id, nonce string) (Outcome, error) {
	session, class, err := s.chunkScope(ctx, t)
	if err != nil {
		return Outcome{}, err
	}
	jpeg, claimed, err := func() ([]byte, *entry, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		e, err := s.chunkEntry(t, id, nonce, session, class)
		if err != nil {
			return nil, nil, err
		}
		p := e.parts
		if p == nil || len(p.data) != p.total {
			return nil, nil, fail("INCOMPLETE_UPLOAD", 400)
		}
		if sha256.Sum256(p.data) != p.expected {
			clear(p.data)
			e.parts = nil
			return nil, nil, fail("CHUNK_HASH_MISMATCH", 422)
		}
		jpeg := p.data
		e.parts = nil
		e.claimed = true
		return jpeg, e, nil
	}()
	if err != nil {
		return Outcome{}, err
	}
	defer clear(jpeg)
	return s.captureClaimed(ctx, t, id, claimed, jpeg)
}
