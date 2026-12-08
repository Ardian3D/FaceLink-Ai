// Package pushnotify owns transport-only notification state. Attendance remains
// authoritative in SQLite; no cloud call occurs inside its transaction.
package pushnotify

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/clock"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"io"
	"regexp"
	"time"
)

var ErrDenied = errors.New("PUSH_FORBIDDEN")
var ErrUnavailable = errors.New("PUSH_UNAVAILABLE")
var ErrInvalid = errors.New("PUSH_INVALID")
var uuid = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
var proofPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_:.\-]+$`)

type Service struct {
	DB      *database.DB
	Clock   clock.Clock
	key     []byte
	Package string
}
type Registration struct {
	Sequence   int64  `json:"sequence"`
	BindingID  string `json:"binding_id,omitempty"`
	Proof      string `json:"proof"`
	Token      string `json:"token"`
	Package    string `json:"package_id"`
	Permission bool   `json:"permission_granted"`
}
type Binding struct {
	ID        string `json:"installation_id"`
	BindingID string `json:"binding_id"`
	Enabled   bool   `json:"enabled"`
}

func New(db *database.DB, clk clock.Clock, key []byte, pkg string) (*Service, error) {
	if db == nil || clk == nil || len(key) != 32 || pkg == "" {
		return nil, ErrInvalid
	}
	return &Service{db, clk, append([]byte(nil), key...), pkg}, nil
}
func QueueOnly(db *database.DB, clk clock.Clock, pkg string) *Service {
	return &Service{DB: db, Clock: clk, Package: pkg}
}
func (s *Service) Close()      { clear(s.key) }
func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
func (s *Service) hash(domain, value string) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte("FaceLink/PUSH01/" + domain + "\x00" + value))
	return hex.EncodeToString(m.Sum(nil))
}
func (s *Service) seal(id, token string) ([]byte, error) {
	b, e := aes.NewCipher(s.key)
	if e != nil {
		return nil, e
	}
	a, e := cipher.NewGCM(b)
	if e != nil {
		return nil, e
	}
	n := make([]byte, a.NonceSize())
	if _, e = io.ReadFull(rand.Reader, n); e != nil {
		return nil, e
	}
	return a.Seal(n, n, []byte(token), []byte("FaceLink/PUSH01/token/v1\x00"+id)), nil
}
func (s *Service) open(id string, raw []byte) (string, error) {
	b, e := aes.NewCipher(s.key)
	if e != nil {
		return "", e
	}
	a, e := cipher.NewGCM(b)
	if e != nil || len(raw) < a.NonceSize() {
		return "", ErrInvalid
	}
	p, e := a.Open(nil, raw[:a.NonceSize()], raw[a.NonceSize():], []byte("FaceLink/PUSH01/token/v1\x00"+id))
	if e != nil {
		return "", ErrInvalid
	}
	defer clear(p)
	return string(p), nil
}
func (s *Service) tx(ctx context.Context, fn func(*sql.Conn) error) error {
	c, e := s.DB.Conn(ctx)
	if e != nil {
		return e
	}
	defer c.Close()
	if _, e = c.ExecContext(ctx, "BEGIN IMMEDIATE"); e != nil {
		return e
	}
	defer c.ExecContext(context.Background(), "ROLLBACK")
	if e = fn(c); e != nil {
		return e
	}
	_, e = c.ExecContext(ctx, "COMMIT")
	return e
}
func (s *Service) Register(ctx context.Context, user, session, id string, r Registration) (Binding, error) {
	if len(s.key) != 32 {
		return Binding{}, ErrUnavailable
	}
	if r.Sequence < 1 || r.Sequence > 9007199254740991 || !uuid.MatchString(id) || !proofPattern.MatchString(r.Proof) || r.Package != s.Package || (r.Permission && !validToken(r.Token)) {
		return Binding{}, ErrInvalid
	}
	out := Binding{ID: id}
	e := s.tx(ctx, func(c *sql.Conn) error {
		var n int
		if c.QueryRowContext(ctx, `SELECT count(*) FROM users u JOIN session_tokens t ON t.user_id=u.id WHERE u.id=? AND t.id=? AND u.status='active' AND u.role IN('mahasiswa','dosen') AND t.revoked_at IS NULL AND t.absolute_expires_at>?`, user, session, stamp(s.Clock.Now())).Scan(&n) != nil || n != 1 {
			return ErrDenied
		}
		var oldRevision int64
		var oldProof, oldUser, oldSession, oldHash, oldBinding string
		var enabled int
		e := c.QueryRowContext(ctx, `SELECT revision,proof_hash,user_id,session_id,token_hash,binding_id,enabled FROM push_installations WHERE id=?`, id).Scan(&oldRevision, &oldProof, &oldUser, &oldSession, &oldHash, &oldBinding, &enabled)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		exists := e == nil
		if exists && subtle.ConstantTimeCompare([]byte(oldProof), []byte(s.hash("proof", id+r.Proof))) != 1 {
			return ErrDenied
		}
		if exists && r.Sequence < oldRevision {
			return ErrDenied
		}
		if exists && r.Sequence == oldRevision && (oldUser != user || oldSession != session || oldHash != s.hash("token", r.Token)) {
			return ErrDenied
		}
		if !r.Permission {
			if !exists {
				return nil
			}
			_, e = c.ExecContext(ctx, `UPDATE push_installations SET enabled=0,revoked_at=?,revision=? WHERE id=?`, stamp(s.Clock.Now()), r.Sequence, id)
			if e != nil {
				return e
			}
			_, e = c.ExecContext(ctx, `UPDATE push_outbox SET state='CANCELLED',last_code='PERMISSION_DENIED' WHERE installation_id=? AND state IN('QUEUED','LEASED')`, id)
			return e
		}
		digest := s.hash("token", r.Token)
		var owner string
		e = c.QueryRowContext(ctx, `SELECT id FROM push_installations WHERE token_hash=?`, digest).Scan(&owner)
		if e == nil && owner != id {
			return ErrDenied
		}
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if exists && oldUser == user && oldSession == session && oldHash == digest && enabled == 1 {
			if _, e = c.ExecContext(ctx, `UPDATE push_installations SET revision=? WHERE id=?`, r.Sequence, id); e != nil {
				return e
			}
			out.BindingID = oldBinding
			out.Enabled = true
			return nil
		}
		sealed, e := s.seal(id, r.Token)
		if e != nil {
			return e
		}
		defer clear(sealed)
		out.BindingID = ids.New()
		out.Enabled = true
		if _, e = c.ExecContext(ctx, `UPDATE push_outbox SET state='CANCELLED',last_code='BINDING_CHANGED' WHERE installation_id=? AND state IN('QUEUED','LEASED')`, id); e != nil {
			return e
		}
		_, e = c.ExecContext(ctx, `INSERT INTO push_installations(id,revision,proof_hash,user_id,session_id,binding_id,token_hash,token_cipher,package_id,enabled,updated_at) VALUES(?,?,?,?,?,?,?,?,?,1,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,user_id=excluded.user_id,session_id=excluded.session_id,binding_id=excluded.binding_id,token_hash=excluded.token_hash,token_cipher=excluded.token_cipher,enabled=1,updated_at=excluded.updated_at,revoked_at=NULL`, id, r.Sequence, s.hash("proof", id+r.Proof), user, session, out.BindingID, digest, sealed, r.Package, stamp(s.Clock.Now()))
		return e
	})
	return out, e
}
func (s *Service) Unregister(ctx context.Context, user, id, proof, binding string, sequence int64) error {
	if len(s.key) != 32 {
		return ErrUnavailable
	}
	if sequence < 1 || sequence > 9007199254740991 || !uuid.MatchString(id) || !uuid.MatchString(binding) || !proofPattern.MatchString(proof) {
		return ErrInvalid
	}
	return s.tx(ctx, func(c *sql.Conn) error {
		var owner, hash, epoch string
		var revision int64
		var enabled int
		e := c.QueryRowContext(ctx, `SELECT user_id,proof_hash,binding_id,revision,enabled FROM push_installations WHERE id=?`, id).Scan(&owner, &hash, &epoch, &revision, &enabled)
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		if sequence < revision || sequence == revision && enabled == 1 || owner != user || epoch != binding || subtle.ConstantTimeCompare([]byte(hash), []byte(s.hash("proof", id+proof))) != 1 {
			return ErrDenied
		}
		if _, e = c.ExecContext(ctx, `UPDATE push_installations SET enabled=0,revoked_at=?,revision=? WHERE id=?`, stamp(s.Clock.Now()), sequence, id); e != nil {
			return e
		}
		_, e = c.ExecContext(ctx, `UPDATE push_outbox SET state='CANCELLED',last_code='UNREGISTERED' WHERE installation_id=? AND state IN('QUEUED','LEASED')`, id)
		return e
	})
}

// QueueAttendanceTx is called only for created=true on the authenticated DEVICE
// path, after the attendance row and audit are present, on the SAME connection.
func (s *Service) QueueAttendanceTx(ctx context.Context, c *sql.Conn, record string) error {
	var valid int
	if e := c.QueryRowContext(ctx, `SELECT count(*) FROM attendance_records a WHERE a.id=? AND a.source='recognition' AND a.status IN('present','late') AND EXISTS(SELECT 1 FROM audit_events au WHERE au.entity_id=a.id AND au.action='attendance.recognition_recorded' AND au.actor_type='device')`, record).Scan(&valid); e != nil {
		return e
	}
	if valid != 1 {
		return nil
	}

	rows, e := c.QueryContext(ctx, `SELECT p.account_user_id,'student' FROM attendance_records a JOIN attendance_sessions t ON t.id=a.session_id JOIN people p ON p.id=a.person_id JOIN users u ON u.id=p.account_user_id WHERE a.id=? AND u.role='mahasiswa' AND u.status='active' UNION SELECT l.user_id,'lecturer' FROM attendance_records a JOIN attendance_sessions t ON t.id=a.session_id JOIN class_lecturers l ON l.class_id=t.class_id JOIN users u ON u.id=l.user_id WHERE a.id=? AND u.role='dosen' AND u.status='active'`, record, record)
	if e != nil {
		return e
	}
	type target struct{ user, kind string }
	var targets []target
	for rows.Next() {
		var t target
		if e = rows.Scan(&t.user, &t.kind); e != nil {
			rows.Close()
			return e
		}
		targets = append(targets, t)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, t := range targets {
		if _, e = c.ExecContext(ctx, `INSERT INTO push_events(id,attendance_id,recipient_id,kind,created_at,expires_at) VALUES(?,?,?,?,?,?) ON CONFLICT(attendance_id,recipient_id) DO NOTHING`, ids.New(), record, t.user, t.kind, stamp(s.Clock.Now()), stamp(s.Clock.Now().Add(24*time.Hour))); e != nil {
			return e
		}
		if _, e = c.ExecContext(ctx, `INSERT INTO push_outbox(id,event_id,installation_id,binding_id,state,next_at) SELECT lower(hex(randomblob(16))),e.id,i.id,i.binding_id,'QUEUED',? FROM push_events e JOIN push_installations i ON i.user_id=e.recipient_id JOIN session_tokens st ON st.id=i.session_id WHERE e.attendance_id=? AND e.recipient_id=? AND i.enabled=1 AND st.revoked_at IS NULL AND st.absolute_expires_at>? ON CONFLICT(event_id,installation_id,binding_id) DO NOTHING`, stamp(s.Clock.Now()), record, t.user, stamp(s.Clock.Now())); e != nil {
			return e
		}
	}
	return nil
}

type Detail struct {
	EventID      string `json:"event_id"`
	Kind         string `json:"kind"`
	AttendanceID string `json:"attendance_id"`
	SessionID    string `json:"session_id"`
	Title        string `json:"title"`
	Body         string `json:"body"`
}

func authorized(ctx context.Context, c interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, event, user, now string) bool {
	var n int
	e := c.QueryRowContext(ctx, `SELECT count(*) FROM push_events e JOIN attendance_records a ON a.id=e.attendance_id JOIN attendance_sessions t ON t.id=a.session_id JOIN classes k ON k.id=t.class_id JOIN users u ON u.id=e.recipient_id JOIN people p ON p.id=a.person_id WHERE a.source='recognition' AND a.status IN('present','late') AND e.id=? AND u.id=? AND e.expires_at>? AND u.status='active' AND k.status='active' AND k.deleted_at IS NULL AND ((e.kind='student' AND u.role='mahasiswa' AND p.account_user_id=u.id) OR (e.kind='lecturer' AND u.role='dosen' AND EXISTS(SELECT 1 FROM class_lecturers l WHERE l.class_id=t.class_id AND l.user_id=u.id)))`, event, user, now).Scan(&n)
	return e == nil && n == 1
}
func (s *Service) Detail(ctx context.Context, user, event, binding string) (Detail, error) {
	var d Detail
	if !uuid.MatchString(event) || !uuid.MatchString(binding) {
		return d, ErrInvalid
	}
	e := s.tx(ctx, func(c *sql.Conn) error {
		if !authorized(ctx, c, event, user, stamp(s.Clock.Now())) {
			return ErrDenied
		}
		var n int
		if c.QueryRowContext(ctx, `SELECT count(*) FROM push_installations i JOIN session_tokens st ON st.id=i.session_id WHERE i.binding_id=? AND i.user_id=? AND i.enabled=1 AND st.revoked_at IS NULL AND st.absolute_expires_at>?`, binding, user, stamp(s.Clock.Now())).Scan(&n) != nil || n != 1 {
			return ErrDenied
		}
		return c.QueryRowContext(ctx, `SELECT e.id,e.kind,a.id,a.session_id FROM push_events e JOIN attendance_records a ON a.id=e.attendance_id WHERE e.id=?`, event).Scan(&d.EventID, &d.Kind, &d.AttendanceID, &d.SessionID)
	})
	if e != nil {
		return d, e
	}
	if d.Kind == "student" {
		d.Title = "Absensi Berhasil"
		d.Body = "Kehadiran Anda telah tercatat."
	} else {
		d.Title = "Kehadiran Baru"
		d.Body = "Ketuk untuk melihat rekap kehadiran."
	}
	return d, nil
}

// Display authorization is deliberately limited to generic presentation. It uses
// the installation proof AND a currently valid bound server session, avoiding
// background refresh-token races with the foreground AuthFlow. It exposes no
// attendance/session/class/person detail; taps still require normal Bearer auth.
func (s *Service) Display(ctx context.Context, id, proof, event, binding string) (map[string]string, error) {
	if len(s.key) != 32 {
		return nil, ErrUnavailable
	}
	if !uuid.MatchString(id) || !uuid.MatchString(event) || !uuid.MatchString(binding) || !proofPattern.MatchString(proof) {
		return nil, ErrInvalid
	}
	var kind string
	e := s.tx(ctx, func(c *sql.Conn) error {
		var hash, user string
		var n int
		e := c.QueryRowContext(ctx, `SELECT i.proof_hash,i.user_id FROM push_installations i JOIN session_tokens st ON st.id=i.session_id WHERE i.id=? AND i.binding_id=? AND i.enabled=1 AND st.revoked_at IS NULL AND st.absolute_expires_at>? AND st.refresh_expires_at>?`, id, binding, stamp(s.Clock.Now()), stamp(s.Clock.Now())).Scan(&hash, &user)
		if e != nil || subtle.ConstantTimeCompare([]byte(hash), []byte(s.hash("proof", id+proof))) != 1 || !authorized(ctx, c, event, user, stamp(s.Clock.Now())) {
			return ErrDenied
		}
		if c.QueryRowContext(ctx, `SELECT count(*) FROM push_outbox WHERE event_id=? AND installation_id=? AND binding_id=? AND state IN('QUEUED','LEASED','ACCEPTED')`, event, id, binding).Scan(&n) != nil || n != 1 {
			return ErrDenied
		}
		return c.QueryRowContext(ctx, `SELECT kind FROM push_events WHERE id=?`, event).Scan(&kind)
	})
	if e != nil {
		return nil, e
	}
	out := map[string]string{"event_id": event, "kind": kind}
	if kind == "student" {
		out["title"] = "Absensi Berhasil"
		out["body"] = "Kehadiran Anda telah tercatat."
	} else {
		out["title"] = "Kehadiran Baru"
		out["body"] = "Ketuk untuk melihat rekap kehadiran."
	}
	return out, nil
}

func validToken(s string) bool { return len(s) >= 20 && len(s) <= 4096 && tokenPattern.MatchString(s) }
