// Package pilotmode is the explicit, isolated staging scope. No constructor is
// called by the production/synthetic server. Human mode defaults OFF.
package pilotmode

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"modernc.org/sqlite"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var scopeUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-4[0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}$`)
var ErrDisabled = errors.New("PILOT_DISABLED")
var ErrScope = errors.New("PILOT_SCOPE_REQUIRED")
var ErrStale = errors.New("PILOT_RECOVERY_REQUIRED")

const Fixture = "OFFLINE_SCOPED_FIXTURE"
const Human = "HUMAN_PILOT_STAGING"

type Config struct {
	Mode                                                                             string
	HumanEnabled, OwnerApproved, NoBiometricBackup, AdultCohortConfirmed             bool
	ApprovalReference, PilotID, ClassID, DeviceID, ReviewerID, NoticeText, KeyPolicy string
	Participants                                                                     []string
	StartsAt, EndsAt, DeleteBy                                                       time.Time
	AuditRetentionDays                                                               int
	FixtureSHA256                                                                    []string
	LANBind, LANApprovalReference                                                    string
}

func (c Config) Validate() error {
	if c.LANBind != "" {
		host, port, e := net.SplitHostPort(c.LANBind)
		ip := net.ParseIP(host)
		n, pe := strconv.Atoi(port)
		if e != nil || pe != nil || n < 1024 || n > 65535 || ip == nil || !ip.IsPrivate() || ip.IsLoopback() || ip.To4() == nil || c.LANApprovalReference == "" {
			return ErrScope
		}
	}

	if c.Mode != Fixture && c.Mode != Human {
		return ErrDisabled
	}
	if c.Mode == Fixture && (c.HumanEnabled || c.OwnerApproved || len(c.FixtureSHA256) == 0) {
		return ErrScope
	}
	if c.Mode == Human && (!c.HumanEnabled || !c.OwnerApproved || !c.AdultCohortConfirmed || c.ApprovalReference == "") {
		return ErrDisabled
	}
	if !scopeUUID.MatchString(c.PilotID) || !scopeUUID.MatchString(c.ClassID) || !scopeUUID.MatchString(c.DeviceID) || !scopeUUID.MatchString(c.ReviewerID) || len(c.NoticeText) > 32000 || c.PilotID == "" || c.ClassID == "" || c.ReviewerID == "" || c.NoticeText == "" || c.KeyPolicy != "DPAPI_CURRENT_USER" || !c.NoBiometricBackup || c.StartsAt.IsZero() || !c.EndsAt.After(c.StartsAt) || c.DeleteBy.Before(c.EndsAt) || c.DeleteBy.After(c.EndsAt.Add(24*time.Hour)) || c.AuditRetentionDays < 1 || len(c.Participants) < 1 || len(c.Participants) > 10 {
		return ErrScope
	}
	seen := map[string]bool{}
	for _, v := range c.Participants {
		if !scopeUUID.MatchString(v) || seen[v] {
			return ErrScope
		}
		seen[v] = true
	}
	return nil
}
func (c Config) Digest() string {
	b, _ := json.Marshal(c)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
func (c Config) NoticeDigest() string {
	s := sha256.Sum256([]byte(c.NoticeText))
	return hex.EncodeToString(s[:])
}

type checkpoint struct {
	Scope, KeyVersion string
	Revision          int64
	KeyFloor          uint64
	Poisoned          bool
	MAC               string
}
type Gate struct {
	Config  Config
	DB      *database.DB
	Keys    enrollmentsecure.KeyProvider
	Now     func() time.Time
	anchor  string
	mu      sync.Mutex
	safety  atomic.Int32
	healthy atomic.Bool
}

var registry sync.Map

func init() {
	sqlite.MustRegisterScalarFunction("facelink_pilot_checkpoint", 2, func(_ *sqlite.FunctionContext, a []driver.Value) (driver.Value, error) {
		id, ok := a[0].(string)
		if !ok {
			return nil, ErrStale
		}
		rev, ok := a[1].(int64)
		if !ok {
			return nil, ErrStale
		}
		raw, ok := registry.Load(id)
		if !ok {
			return nil, ErrDisabled
		}
		return int64(1), raw.(*Gate).advance(rev)
	})
}

// Bind requires an explicitly provisioned private DPAPI key root. Fresh DB and
// fresh checkpoint are initialized only when initialize=true; no auto-repair.
func Bind(ctx context.Context, db *database.DB, keys enrollmentsecure.KeyProvider, c Config, anchor string, now func() time.Time, initialize bool) (*Gate, error) {
	if c.Validate() != nil || db == nil || keys == nil || now == nil || !filepath.IsAbs(anchor) {
		return nil, ErrScope
	}
	c.Participants = append([]string(nil), c.Participants...)
	c.FixtureSHA256 = append([]string(nil), c.FixtureSHA256...)
	g := &Gate{Config: c, DB: db, Keys: keys, Now: now, anchor: anchor}
	g.healthy.Store(true)
	var scope string
	var revision int64
	err := db.QueryRowContext(ctx, `SELECT scope_hash,revision FROM pilot_runtime_state WHERE singleton=1`).Scan(&scope, &revision)
	if errors.Is(err, sql.ErrNoRows) && initialize {
		if _, e := os.Lstat(anchor); !os.IsNotExist(e) {
			return nil, ErrStale
		}
		if _, err = db.ExecContext(ctx, `INSERT INTO pilot_runtime_state(singleton,scope_hash,revision,mode) VALUES(1,?,0,?)`, c.Digest(), c.Mode); err != nil {
			return nil, err
		}
		if err = g.write(checkpoint{Scope: c.Digest(), Revision: 0}); err != nil {
			return nil, err
		}
	} else if err != nil || scope != c.Digest() {
		return nil, ErrStale
	}
	if err = g.State(ctx, db); err != nil {
		return nil, err
	}
	if _, loaded := registry.LoadOrStore(c.Digest(), g); loaded {
		return nil, ErrStale
	}
	return g, nil
}
func (g *Gate) Close()         { registry.CompareAndDelete(g.Config.Digest(), g) }
func (g *Gate) Health(ok bool) { g.healthy.Store(ok) }
func (g *Gate) Window() bool {
	n := g.Now()
	return !n.Before(g.Config.StartsAt) && n.Before(g.Config.EndsAt)
}

type rowReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (g *Gate) State(ctx context.Context, r rowReader) error {
	var scope string
	var rev int64
	if r.QueryRowContext(ctx, `SELECT scope_hash,revision FROM pilot_runtime_state WHERE singleton=1`).Scan(&scope, &rev) != nil || scope != g.Config.Digest() {
		return ErrStale
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	a, e := g.read()
	if e != nil || a.Scope != scope || a.Poisoned || a.Revision != rev {
		return ErrStale
	}
	return nil
}
func (g *Gate) Work(ctx context.Context, r rowReader) error {
	if g == nil || !g.healthy.Load() || g.Config.Validate() != nil {
		return ErrDisabled
	}
	if !g.Window() {
		return ErrScope
	}
	if e := g.State(ctx, r); e != nil {
		return e
	}
	_, key, e := g.Keys.Active(ctx, enrollmentsecure.Template)
	defer clear(key)
	if e != nil || len(key) != 32 {
		return ErrScope
	}
	return nil
}
func (g *Gate) Person(ctx context.Context, c *sql.Conn, person string) error {
	found := false
	for _, v := range g.Config.Participants {
		if v == person {
			found = true
		}
	}
	if !found {
		return ErrScope
	}
	var n int
	e := c.QueryRowContext(ctx, `SELECT count(*) FROM class_memberships m JOIN classes k ON k.id=m.class_id WHERE m.person_id=? AND m.class_id=? AND m.left_at IS NULL AND k.status='active' AND k.deleted_at IS NULL`, person, g.Config.ClassID).Scan(&n)
	if e != nil || n != 1 {
		return ErrScope
	}
	return nil
}

// Device authorization is called inside the SAME attendance transaction both
// before matching and immediately before writing its selected subject.
func (g *Gate) AdmitTx(ctx context.Context, c *sql.Conn, device, session, class, person string) error {
	if e := g.Work(ctx, c); e != nil {
		return e
	}
	if g.Config.DeviceID == "" || device != g.Config.DeviceID || class != g.Config.ClassID || session == "" {
		return ErrScope
	}
	if person == "" {
		return nil
	}
	if e := g.Person(ctx, c, person); e != nil {
		return e
	}
	var n int
	e := c.QueryRowContext(ctx, `SELECT count(*) FROM pilot_consent_records g JOIN people p ON p.id=g.person_id WHERE g.person_id=? AND g.purpose='face_enrollment' AND g.status='granted' AND g.subject_user_id=p.account_user_id AND g.notice_version='pilot-v1' AND g.policy_version='pilot-v1' AND g.notice_digest=? AND g.scope_expires_at>? AND (?<>'HUMAN_PILOT_STAGING' OR (g.adult_attested=1 AND g.voluntary_attested=1))`, person, g.Config.NoticeDigest(), g.Now().UTC().Format(time.RFC3339Nano), g.Config.Mode).Scan(&n)
	if e != nil || n != 1 {
		return ErrScope
	}
	return nil
}
func (g *Gate) Tables(q string) string {
	return strings.NewReplacer("face_enrollment_submissions", "pilot_face_enrollment_submissions", "face_enrollments", "pilot_face_enrollments", "face_templates", "pilot_face_templates", "consent_records", "pilot_consent_records", "t.synthetic_only=1", "t.synthetic_only=0").Replace(q)
}
func (g *Gate) AllowJPEG(b []byte) error {
	if g.Config.Mode == Human {
		return nil
	}
	s := sha256.Sum256(b)
	v := hex.EncodeToString(s[:])
	for _, allowed := range g.Config.FixtureSHA256 {
		if v == allowed {
			return nil
		}
	}
	return ErrScope
}
func (g *Gate) Metadata() (string, string, string) {
	return g.Config.PilotID, g.Config.NoticeDigest(), g.Config.Mode
}

// Call only after acquiring the sole DB connection, for an authenticated
// withdrawal transaction. This allows safety deletion even with failed keys.
func (g *Gate) Safety() func() { g.safety.Add(1); return func() { g.safety.Add(-1) } }
func (g *Gate) advance(rev int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	a, e := g.read()
	if e != nil {
		if g.safety.Load() > 0 {
			// A key-loss withdrawal must survive later key recovery + DB rollback.
			// Persist an independent fail-closed tombstone; never auto-remove it.
			f, err := os.OpenFile(g.anchor+".locked", os.O_CREATE|os.O_WRONLY, 0600)
			if err != nil {
				return ErrStale
			}
			_, err = f.WriteAt([]byte("PILOT_RECOVERY_REQUIRED"), 0)
			if err == nil {
				err = f.Sync()
			}
			ce := f.Close()
			if err != nil || ce != nil {
				return ErrStale
			}
			return nil
		}
		return ErrStale
	}
	if a.Poisoned || rev != a.Revision+1 {
		if g.safety.Load() == 0 {
			return ErrStale
		}
		a.Poisoned = true
		if rev > a.Revision {
			a.Revision = rev
		}
		return g.write(a)
	}
	a.Revision = rev
	return g.write(a)
}
func (g *Gate) read() (checkpoint, error) {
	var a checkpoint
	if _, e := os.Lstat(g.anchor + ".locked"); !os.IsNotExist(e) {
		return a, ErrStale
	}
	info, e := os.Lstat(g.anchor)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return a, ErrStale
	}
	raw, e := os.ReadFile(g.anchor)
	if e != nil || json.Unmarshal(raw, &a) != nil {
		return a, ErrStale
	}
	if provider, ok := g.Keys.(interface {
		Revision(context.Context) (uint64, error)
	}); ok {
		rev, e := provider.Revision(context.Background())
		if e != nil || rev < a.KeyFloor {
			return a, ErrStale
		}
	} else {
		return a, ErrStale
	}
	key, e := g.Keys.ByVersion(context.Background(), enrollmentsecure.Template, a.KeyVersion)
	defer clear(key)
	if e != nil {
		return a, ErrStale
	}
	got, e := hex.DecodeString(a.MAC)
	if e != nil {
		return a, ErrStale
	}
	a.MAC = ""
	body, _ := json.Marshal(a)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("FaceLink/PilotCheckpoint/v1\x00"))
	mac.Write(body)
	if !hmac.Equal(got, mac.Sum(nil)) {
		return a, ErrStale
	}
	return a, nil
}
func (g *Gate) write(a checkpoint) error {
	version, key, e := g.Keys.Active(context.Background(), enrollmentsecure.Template)
	defer clear(key)
	if e != nil {
		return ErrStale
	}
	if provider, ok := g.Keys.(interface {
		Revision(context.Context) (uint64, error)
	}); ok {
		rev, e := provider.Revision(context.Background())
		if e != nil {
			return ErrStale
		}
		if rev > a.KeyFloor {
			a.KeyFloor = rev
		}
	} else {
		return ErrStale
	}
	a.KeyVersion = version
	a.MAC = ""
	body, _ := json.Marshal(a)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("FaceLink/PilotCheckpoint/v1\x00"))
	mac.Write(body)
	a.MAC = hex.EncodeToString(mac.Sum(nil))
	raw, _ := json.Marshal(a)
	f, e := os.CreateTemp(filepath.Dir(g.anchor), ".pilot-checkpoint-*.tmp")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(raw); e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return replaceCheckpoint(f.Name(), g.anchor)
}

func (g *Gate) AllowedPerson(person string) bool {
	for _, v := range g.Config.Participants {
		if v == person {
			return true
		}
	}
	return false
}

// ReserveKeyFloor must run with all workers drained and the sole DB connection
// held. Reserve the post-revocation floor BEFORE revoking a historical key.
// A failed subsequent operator action leaves work denied; never auto-repair.
func (g *Gate) ReserveKeyFloor(ctx context.Context, c *sql.Conn, floor uint64) error {
	if e := g.State(ctx, c); e != nil {
		return e
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	a, e := g.read()
	if e != nil || floor <= a.KeyFloor {
		return ErrStale
	}
	a.KeyFloor = floor
	return g.write(a)
}
