// Package pilotcontract is an isolated staging control-plane candidate. It does
// not start a host, register a route, alter synthetic guards or process a face.
// Only hash-pinned offline fixtures can be admitted; human admission is sealed.
package pilotcontract

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/authz"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"github.com/google/uuid"
	"slices"
	"time"
)

//go:embed 00010_pilot_candidate.sql
var MigrationSQL string
var ErrGate = errors.New("PILOT_PREREQUISITE_REQUIRED")
var ErrHumanDisabled = errors.New("HUMAN_RUNTIME_DISABLED")

const HumanRuntimeImplemented = false
const DataClass = "OFFLINE_CONTRACT_FIXTURE"

// Policy is trusted operator configuration, never a client request. Approval
// fields remain unset in the delivered draft. Fixture tests use dummy decisions.
type Policy struct {
	PilotID, ClassID, DeviceID, ReviewerID, OwnerDecision, NoticeVersion, NoticeDigest string
	StartsAt, EndsAt, DeleteBy                                                         time.Time
	Staging, ExplicitlyApproved, NoBiometricBackups                                    bool
	KeyPolicy                                                                          string
	Participants                                                                       []string
	FixtureSHA256                                                                      string
}

func validID(s string) bool {
	v, e := uuid.Parse(s)
	return e == nil && v != uuid.Nil && v.String() == s
}
func validDigest(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == s
}
func (p Policy) Validate(now time.Time) error {
	if !p.Staging || !p.ExplicitlyApproved || !validID(p.OwnerDecision) || !validID(p.PilotID) || !validID(p.ClassID) || !validID(p.DeviceID) || !validID(p.ReviewerID) || p.NoticeVersion != NoticeVersion || p.NoticeDigest != NoticeSHA256() || p.KeyPolicy != "DPAPI_CURRENT_USER" || !p.NoBiometricBackups || p.StartsAt.IsZero() || !p.EndsAt.After(p.StartsAt) || now.Before(p.StartsAt) || !now.Before(p.EndsAt) || p.DeleteBy.Before(p.EndsAt) || p.DeleteBy.After(p.EndsAt.Add(24*time.Hour)) || len(p.Participants) == 0 || len(p.Participants) > 10 || !validDigest(p.FixtureSHA256) {
		return ErrGate
	}
	seen := map[string]bool{}
	for _, id := range p.Participants {
		if !validID(id) || seen[id] {
			return ErrGate
		}
		seen[id] = true
	}
	return nil
}

// Scope must re-read authenticated session, roster, binding, reviewer/device,
// class and OPEN attendance-session authorization from existing Go services.
// This is mandatory even in fixtures; never construct it from JSON booleans.
type Scope interface {
	Check(context.Context, authz.Principal, string, string, string, string) error
}
type Readiness interface {
	TemplateReady(context.Context, string) bool
}
type Store struct {
	DB     *sql.DB
	Keys   enrollmentsecure.KeyProvider
	Scope  Scope
	Ready  Readiness
	Now    func() time.Time
	Policy Policy
}

func (s *Store) gate(ctx context.Context, p authz.Principal, action, person, session string) error {
	if s == nil || s.DB == nil || s.Keys == nil || s.Scope == nil || s.Now == nil {
		return ErrGate
	}
	if err := s.Policy.Validate(s.Now()); err != nil {
		return err
	}
	if !slices.Contains(s.Policy.Participants, person) || !validID(p.UserID) {
		return ErrGate
	}
	if action == "REVIEW" {
		if authz.CanManageBiometrics(p) != nil || p.UserID != s.Policy.ReviewerID {
			return ErrGate
		}
	} else if action != "ATTENDANCE" {
		if !p.IsMahasiswa() || p.PersonID != person {
			return ErrGate
		}
	}
	if err := s.Scope.Check(ctx, p, action, person, s.Policy.ClassID, session); err != nil {
		return ErrGate
	}
	_, key, err := s.Keys.Active(ctx, enrollmentsecure.Template)
	defer clear(key)
	if err != nil || len(key) != 32 {
		return ErrGate
	}
	return nil
}
func (s *Store) HumanAdmission(context.Context) error { return ErrHumanDisabled }
func (s *Store) GrantFixtureConsent(ctx context.Context, p authz.Principal, person, digest string, adult, voluntary bool) error {
	if err := s.gate(ctx, p, "CONSENT", person, ""); err != nil {
		return err
	}
	if !adult || !voluntary || digest != s.Policy.NoticeDigest {
		return ErrGate
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO pilot_candidate_grants(pilot_id,person_id,grant_id,notice_digest,adult,voluntary,granted_at,expires_at,data_class) VALUES(?,?,?,?,1,1,?,?,?)`, s.Policy.PilotID, person, ids.New(), digest, s.Now().UTC().Format(time.RFC3339Nano), s.Policy.EndsAt.UTC().Format(time.RFC3339Nano), DataClass)
	if err != nil {
		return ErrGate
	}
	if err = s.audit(ctx, tx, "CONSENT_GRANTED"); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) validConsent(ctx context.Context, person string) error {
	var digest, expires string
	var withdrawn sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT notice_digest,expires_at,withdrawn_at FROM pilot_candidate_grants WHERE pilot_id=? AND person_id=? AND data_class=?`, s.Policy.PilotID, person, DataClass).Scan(&digest, &expires, &withdrawn)
	expiry, e := time.Parse(time.RFC3339Nano, expires)
	if err != nil || e != nil || withdrawn.Valid || digest != s.Policy.NoticeDigest || !s.Now().Before(expiry) {
		return ErrGate
	}
	return nil
}

// FixtureAdmission proves policy composition; it does not create a template or
// attendance. The actual service must recheck under its existing DB transaction.
func (s *Store) FixtureAdmission(ctx context.Context, p authz.Principal, person, action, device, session string, jpeg []byte) error {
	if action != "ENROLLMENT" && action != "REVIEW" && action != "ATTENDANCE" {
		return ErrGate
	}
	if err := s.gate(ctx, p, action, person, session); err != nil {
		return err
	}
	if err := s.validConsent(ctx, person); err != nil {
		return err
	}
	if action == "ATTENDANCE" {
		if device != s.Policy.DeviceID || !validID(session) || s.Ready == nil || !s.Ready.TemplateReady(ctx, person) {
			return ErrGate
		}
	}
	sum := sha256.Sum256(jpeg)
	if hex.EncodeToString(sum[:]) != s.Policy.FixtureSHA256 {
		return ErrGate
	}
	normalized, _, _, err := enrollmentsecure.NormalizeJPEG(jpeg)
	defer clear(normalized)
	return err
}
func (s *Store) WithdrawFixtureConsent(ctx context.Context, p authz.Principal, person string) error {
	// Withdrawal is available after pilot expiry and even if encryption keys are
	// lost. It must not depend on admission health or a live recognition session.
	if s == nil || s.DB == nil || s.Now == nil || s.Scope == nil || !p.IsMahasiswa() || p.PersonID != person || !slices.Contains(s.Policy.Participants, person) {
		return ErrGate
	}
	if s.Scope.Check(ctx, p, "WITHDRAW", person, s.Policy.ClassID, "") != nil {
		return ErrGate
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE pilot_candidate_grants SET withdrawn_at=? WHERE pilot_id=? AND person_id=? AND withdrawn_at IS NULL`, s.Now().UTC().Format(time.RFC3339Nano), s.Policy.PilotID, person)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	if err = s.audit(ctx, tx, "CONSENT_WITHDRAWN"); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) audit(ctx context.Context, tx *sql.Tx, action string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO pilot_candidate_audit(id,occurred_at,pilot_id,action) VALUES(?,?,?,?)`, ids.New(), s.Now().UTC().Format(time.RFC3339Nano), s.Policy.PilotID, action)
	return err
}
