package pilotcontract

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/auth"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/authz"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentfixture"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/migrations"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeScope struct{ denied bool }

func (f *fakeScope) Check(context.Context, authz.Principal, string, string, string, string) error {
	if f.denied {
		return ErrGate
	}
	return nil
}

type fakeReady struct{ ready bool }

func (f *fakeReady) TemplateReady(context.Context, string) bool { return f.ready }

type fakeKeys struct{ lost bool }

func (f *fakeKeys) Active(context.Context, string) (string, []byte, error) {
	if f.lost {
		return "", nil, ErrGate
	}
	return "UNIT_ONLY", bytes.Repeat([]byte{17}, 32), nil
}
func (f *fakeKeys) ByVersion(ctx context.Context, p, v string) ([]byte, error) {
	_, b, e := f.Active(ctx, p)
	return b, e
}
func fixture(t *testing.T) (*Store, authz.Principal, []byte, *time.Time, *fakeScope, *fakeKeys, *fakeReady) {
	t.Helper()
	ctx := context.Background()
	db, e := database.Open(ctx, filepath.Join(t.TempDir(), "candidate.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	dir, e := enrollmentfixture.PrepareMigrations(filepath.Join("..", "..", "migrations"), filepath.Join(t.TempDir(), "migrations"))
	if e != nil {
		t.Fatal(e)
	}
	status, e := migrations.Run(ctx, db, dir)
	if e != nil || status.CurrentVersion != 9 {
		t.Fatal("existing ledger not 9")
	}
	if e = os.WriteFile(filepath.Join(dir, "00010_pilot_candidate.sql"), []byte(MigrationSQL), 0600); e != nil {
		t.Fatal(e)
	}
	status, e = migrations.Run(ctx, db, dir)
	if e != nil || status.CurrentVersion != 10 {
		t.Fatal("candidate migration failed", e)
	}
	again, e := migrations.Run(ctx, db, dir)
	if e != nil || again.Applied != 0 {
		t.Fatal("ledger/checksum recheck failed")
	}
	now := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	person := ids.New()
	var b bytes.Buffer
	if e = jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 128, 128)), &jpeg.Options{Quality: 85}); e != nil {
		t.Fatal(e)
	}
	jpg := b.Bytes()
	sum := sha256.Sum256(jpg)
	scope := &fakeScope{}
	keys := &fakeKeys{}
	ready := &fakeReady{}
	s := &Store{DB: db.DB, Now: func() time.Time { return now }, Scope: scope, Keys: keys, Ready: ready, Policy: Policy{PilotID: ids.New(), ClassID: ids.New(), DeviceID: ids.New(), ReviewerID: ids.New(), OwnerDecision: ids.New(), NoticeVersion: NoticeVersion, NoticeDigest: NoticeSHA256(), StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour), DeleteBy: now.Add(25 * time.Hour), Staging: true, ExplicitlyApproved: true, NoBiometricBackups: true, KeyPolicy: "DPAPI_CURRENT_USER", Participants: []string{person}, FixtureSHA256: hex.EncodeToString(sum[:])}}
	return s, authz.Principal{UserID: ids.New(), PersonID: person, Role: auth.RoleMahasiswa}, jpg, &now, scope, keys, ready
}
func TestHumanCannotBeEnabledAndDefaultFailsClosed(t *testing.T) {
	var s Store
	if s.HumanAdmission(context.Background()) != ErrHumanDisabled {
		t.Fatal("default enabled")
	}
	candidate, _, _, _, _, _, _ := fixture(t)
	if candidate.HumanAdmission(context.Background()) != ErrHumanDisabled || HumanRuntimeImplemented {
		t.Fatal("policy enabled human")
	}
	if (Policy{}).Validate(time.Now()) == nil {
		t.Fatal("unset policy admitted")
	}
}
func TestOfflineNoticeConsentScopeAndWithdrawal(t *testing.T) {
	s, p, jpg, now, scope, keys, ready := fixture(t)
	ctx := context.Background()
	person := p.PersonID
	admit := func(action, device, session string) error {
		return s.FixtureAdmission(ctx, p, person, action, device, session, jpg)
	}
	if admit("ENROLLMENT", "", "") == nil {
		t.Fatal("absent consent admitted")
	}
	if s.GrantFixtureConsent(ctx, p, person, s.Policy.NoticeDigest, false, true) == nil {
		t.Fatal("minor admitted")
	}
	if s.GrantFixtureConsent(ctx, p, person, strings.Repeat("b", 64), true, true) == nil {
		t.Fatal("notice mismatch")
	}
	if e := s.GrantFixtureConsent(ctx, p, person, s.Policy.NoticeDigest, true, true); e != nil {
		t.Fatal(e)
	}
	if e := admit("ENROLLMENT", "", ""); e != nil {
		t.Fatal(e)
	}
	if s.GrantFixtureConsent(ctx, p, person, s.Policy.NoticeDigest, true, true) == nil {
		t.Fatal("duplicate grant replaced ledger")
	}
	scope.denied = true
	if admit("ENROLLMENT", "", "") == nil {
		t.Fatal("scope bypass")
	}
	scope.denied = false
	keys.lost = true
	if admit("ENROLLMENT", "", "") == nil {
		t.Fatal("key loss bypass")
	}
	keys.lost = false
	session := ids.New()
	if admit("ATTENDANCE", s.Policy.DeviceID, session) == nil {
		t.Fatal("missing template admitted")
	}
	ready.ready = true
	if admit("ATTENDANCE", ids.New(), session) == nil {
		t.Fatal("wrong terminal admitted")
	}
	if e := admit("ATTENDANCE", s.Policy.DeviceID, session); e != nil {
		t.Fatal(e)
	}
	other := authz.Principal{UserID: ids.New(), Role: auth.RoleAdmin}
	if s.FixtureAdmission(ctx, other, person, "REVIEW", "", "", jpg) == nil {
		t.Fatal("wrong reviewer admitted")
	}
	other.UserID = s.Policy.ReviewerID
	if e := s.FixtureAdmission(ctx, other, person, "REVIEW", "", "", jpg); e != nil {
		t.Fatal(e)
	}
	*now = s.Policy.EndsAt
	if admit("ATTENDANCE", s.Policy.DeviceID, session) == nil {
		t.Fatal("expired pilot admitted")
	}
	keys.lost = true
	if e := s.WithdrawFixtureConsent(ctx, p, person); e != nil {
		t.Fatal("withdraw depends on lost key or expired window", e)
	}
	keys.lost = false
	*now = s.Policy.StartsAt.Add(time.Minute)
	if admit("ATTENDANCE", s.Policy.DeviceID, session) == nil {
		t.Fatal("clock rollback resurrected withdrawn grant")
	}
	if e := s.WithdrawFixtureConsent(ctx, p, person); e != nil {
		t.Fatal("withdraw not idempotent")
	}
	if s.FixtureAdmission(ctx, p, person, "ENROLLMENT", "", "", append(jpg, 1)) == nil {
		t.Fatal("unpinned data accepted")
	}
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM pilot_candidate_audit`).Scan(&n)
	if n != 2 {
		t.Fatal("audit should contain only grant and withdrawal")
	}
}
func TestPolicyMatrixAndAuditFailure(t *testing.T) {
	s, p, _, now, _, _, _ := fixture(t)
	valid := s.Policy
	cases := map[string]func(*Policy){"not staging": func(p *Policy) { p.Staging = false }, "not approved": func(p *Policy) { p.ExplicitlyApproved = false }, "missing decision": func(p *Policy) { p.OwnerDecision = "" }, "backup undecided": func(p *Policy) { p.NoBiometricBackups = false }, "wrong key policy": func(p *Policy) { p.KeyPolicy = "" }, "too late deletion": func(p *Policy) { p.DeleteBy = p.EndsAt.Add(25 * time.Hour) }, "no allowlist": func(p *Policy) { p.Participants = nil }, "duplicate": func(p *Policy) { p.Participants = append(p.Participants, p.Participants[0]) }, "invalid digest": func(p *Policy) { p.NoticeDigest = "bad" }}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			v := valid
			v.Participants = append([]string(nil), valid.Participants...)
			change(&v)
			if v.Validate(*now) == nil {
				t.Fatal("invalid policy admitted")
			}
		})
	}
	if _, e := s.DB.Exec(`CREATE TRIGGER deny_pilot_audit BEFORE INSERT ON pilot_candidate_audit BEGIN SELECT RAISE(ABORT,'UNIT AUDIT FAILURE');END`); e != nil {
		t.Fatal(e)
	}
	if s.GrantFixtureConsent(context.Background(), p, p.PersonID, s.Policy.NoticeDigest, true, true) == nil {
		t.Fatal("unaudited consent committed")
	}
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM pilot_candidate_grants`).Scan(&n)
	if n != 0 {
		t.Fatal("consent survived audit rollback")
	}
	var fk int
	s.DB.QueryRow(`PRAGMA foreign_keys`).Scan(&fk)
	if fk != 1 {
		t.Fatal("foreign keys disabled")
	}
	var dummy enrollmentsecure.KeyProvider = s.Keys
	_ = dummy
}
