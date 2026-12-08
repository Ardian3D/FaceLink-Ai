package emailotp

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/auth"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentfixture"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/migrations"
)

func wrongCode(code string) string {
	if code == "0000" {
		return "0001"
	}
	return "0000"
}

func TestOTP04Schema9AndCrossAccountBinding(t *testing.T) {
	f := &fakeSender{}
	s, db, _ := fixture(t, f)
	dir, err := enrollmentfixture.PrepareMigrations(filepath.Join("..", "..", "migrations"), filepath.Join(t.TempDir(), "schema9"))
	if err != nil {
		t.Fatal(err)
	}
	status, err := migrations.Run(context.Background(), db, dir)
	if err != nil || status.CurrentVersion != 9 {
		t.Fatal("schema9 compatibility failed")
	}
	for _, email := range []string{"one@example.test", "two@example.test"} {
		seed(t, db, email, auth.RoleMahasiswa, auth.StatusActive)
	}
	one := request(t, s, "one@example.test")
	two := request(t, s, "two@example.test")
	// Deliberately distinct dummy values avoid a probabilistic 4-digit collision.
	for c, code := range map[string]string{one.ChallengeID: "0001", two.ChallengeID: "9999"} {
		var uid, binding string
		if err := db.QueryRow(`SELECT user_id,email_binding FROM email_otp_challenges WHERE id=?`, c).Scan(&uid, &binding); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE email_otp_challenges SET verifier=? WHERE id=?`, s.verifier(c, uid, binding, code), c); err != nil {
			t.Fatal(err)
		}
	}
	verify(t, s, two, "0001", ErrInvalid)
	verify(t, s, one, "0001", nil)
	verify(t, s, two, "9999", nil)
}

func TestOTP04CutoverRejectsLegacyVerifierAndFormats(t *testing.T) {
	f := &fakeSender{}
	s, db, _ := fixture(t, f)
	uid := seed(t, db, "person@example.test", auth.RoleAdmin, auth.StatusActive)
	c := request(t, s, "person@example.test")
	legacy := s.digest("facelink/email-otp/challenge/v1", c.ChallengeID, uid, "person@example.test", "04271234")
	if _, err := db.Exec(`UPDATE email_otp_challenges SET verifier=? WHERE id=?`, legacy, c.ChallengeID); err != nil {
		t.Fatal(err)
	}
	verify(t, s, c, "04271234", ErrValidation)
	verify(t, s, c, "0427", ErrInvalid) // No truncation or verifier fallback.
	verify(t, s, c, f.latest(t).code, ErrInvalid)
	for _, code := range []string{"0000", "0001", "9999"} {
		if !validCode(code) {
			t.Fatal("valid boundary rejected")
		}
	}
	for _, code := range []string{"123", "12345", "12345678", "１２３４", "123x"} {
		_, err := s.Verify(context.Background(), ids.New(), code, "format-ip")
		if !errors.Is(err, ErrValidation) {
			t.Fatal("invalid format accepted")
		}
	}
}

func TestOTP04CorrectThirdAttemptSucceeds(t *testing.T) {
	f := &fakeSender{}
	s, db, _ := fixture(t, f)
	seed(t, db, "person@example.test", auth.RoleAdmin, auth.StatusActive)
	c := request(t, s, "person@example.test")
	code := f.latest(t).code
	verify(t, s, c, wrongCode(code), ErrInvalid)
	verify(t, s, c, wrongCode(code), ErrInvalid)
	verify(t, s, c, code, nil)
	verify(t, s, c, code, ErrInvalid)
	var wrong, consumed int
	if err := db.QueryRow(`SELECT attempts,consumed FROM email_otp_challenges WHERE id=?`, c.ChallengeID).Scan(&wrong, &consumed); err != nil || wrong != 2 || consumed != 1 {
		t.Fatal("successful verification counted as wrong attempt")
	}
}

func TestOTP04AccountFailuresSurviveResendRestartAndExpire(t *testing.T) {
	f := &fakeSender{}
	s, db, clk := fixture(t, f)
	seed(t, db, "person@example.test", auth.RoleMahasiswa, auth.StatusActive)
	for range 2 {
		c := request(t, s, " PERSON@EXAMPLE.TEST ")
		bad := wrongCode(f.latest(t).code)
		for range 3 {
			verify(t, s, c, bad, ErrInvalid)
		}
		verify(t, s, c, f.latest(t).code, ErrInvalid)
		clk.Advance(Cooldown)
	}
	s.Close()
	path := db.Path()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := database.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	r, err := New(reopened, clk, []byte(strings.Repeat("k", 32)), f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	c := request(t, r, "person@example.test")
	_, err = r.Verify(context.Background(), c.ChallengeID, f.latest(t).code, "different-ip")
	var rate *RateError
	if !errors.As(err, &rate) || rate.RetryAfter <= 0 || rate.RetryAfter > 600 {
		t.Fatal("account failures reset on resend/restart")
	}
	// Blocked requests do not extend the penalty. It is never a permanent lock.
	clk.Advance(10 * time.Minute)
	c = request(t, r, "person@example.test")
	verify(t, r, c, f.latest(t).code, nil)
}

func TestOTP04ConcurrentWrongAttemptsAcrossServices(t *testing.T) {
	f := &fakeSender{}
	s, db, clk := fixture(t, f)
	seed(t, db, "person@example.test", auth.RoleDosen, auth.StatusActive)
	c := request(t, s, "person@example.test")
	code := f.latest(t).code
	otherDB, err := database.Open(context.Background(), db.Path())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = otherDB.Close() })
	r, err := New(otherDB, clk, []byte(strings.Repeat("k", 32)), f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			svc := s
			if i%2 == 1 {
				svc = r
			}
			_, err := svc.Verify(context.Background(), c.ChallengeID, wrongCode(code), "same-ip")
			if !errors.Is(err, ErrInvalid) {
				t.Error("concurrent failure changed contract")
			}
		}()
	}
	wg.Wait()
	var n int
	if err := db.QueryRow(`SELECT attempts FROM email_otp_challenges WHERE id=?`, c.ChallengeID).Scan(&n); err != nil || n != 3 {
		t.Fatal("atomic attempt cap exceeded")
	}
	verify(t, r, c, code, ErrInvalid)
}

func TestOTP04SlidingWindowAcrossBoundaryAndInstances(t *testing.T) {
	s, db, clk := fixture(t, &fakeSender{})
	r, err := New(db, clk, []byte(strings.Repeat("k", 32)), &fakeSender{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	clk.Advance(59 * time.Minute)
	take := func(svc *Service) bool {
		t.Helper()
		allowed := false
		err := svc.transaction(context.Background(), func(c *sql.Conn) error {
			var err error
			allowed, _, err = svc.take(context.Background(), c, "sliding-test", "email", 2, time.Hour)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return allowed
	}
	if !take(s) || !take(r) {
		t.Fatal("initial admission failed")
	}
	clk.Advance(2 * time.Minute)
	if take(r) {
		t.Fatal("hour boundary reset sliding counter")
	}
	clk.Advance(58 * time.Minute)
	if !take(r) {
		t.Fatal("expired event blocked admission")
	}
}

func TestOTP04ParallelRequestsShareEmailBudgetAndCampusIP(t *testing.T) {
	f := &fakeSender{}
	s, db, clk := fixture(t, f)
	r, err := New(db, clk, []byte(strings.Repeat("k", 32)), f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	seed(t, db, "person@example.test", auth.RoleDosen, auth.StatusActive)
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			svc := s
			if i%2 == 1 {
				svc = r
			}
			if _, err := svc.Request(context.Background(), "PERSON@EXAMPLE.TEST", "campus-ip"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	idle(t, s)
	idle(t, r)
	if f.count() != 1 {
		t.Fatal("parallel requests bypassed cooldown")
	}
	// A class of 60 accounts can request from one NAT; email budgets are separate.
	for i := range 60 {
		if _, err := s.Request(context.Background(), ids.New()+"@example.test", "campus-ip"); err != nil {
			t.Fatal("campus NAT blocked normal class requests", i)
		}
	}
	idle(t, s)
}

func TestOTP04PolicyBounds(t *testing.T) {
	p, err := LoadPolicy(func(string) (string, bool) { return "", false })
	if err != nil || p != DefaultPolicy() {
		t.Fatal("defaults changed")
	}
	for _, v := range []string{"0", "-1", "6", "garbage"} {
		_, err := LoadPolicy(func(k string) (string, bool) {
			if k == "FACELINK_OTP_SENDS_PER_HOUR" {
				return v, true
			}
			return "", false
		})
		if err == nil {
			t.Fatal("unsafe policy accepted")
		}
	}
}

func TestOTP04BlockedSourceDoesNotDrainGlobalBudget(t *testing.T) {
	s, _, _ := fixture(t, &fakeSender{})
	admit := func(ip string, want bool) {
		t.Helper()
		err := s.transaction(context.Background(), func(c *sql.Conn) error {
			ok, _, err := s.takeSources(context.Background(), c, "source-test", ip, 2, 1, time.Hour)
			if err == nil && ok != want {
				t.Error("source/global admission mismatch")
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	admit("blocked-ip", true)
	for range 10 {
		admit("blocked-ip", false)
	}
	admit("other-ip", true)
	admit("third-ip", false)
}
