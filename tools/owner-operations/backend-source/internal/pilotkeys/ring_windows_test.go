//go:build windows

package pilotkeys

import (
	"context"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRingRotationRestartRevocationAADAndLoss(t *testing.T) {
	root := filepath.Join(t.TempDir(), "ring")
	r, err := ProvisionRing(DPAPIPersistent, root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	b := enrollmentsecure.Binding{Purpose: enrollmentsecure.Template, RecordID: "11111111-1111-4111-8111-111111111111", SubmissionID: "22222222-2222-4222-8222-222222222222", PersonID: "33333333-3333-4333-8333-333333333333", ConsentID: "44444444-4444-4444-8444-444444444444", ModelID: "unit-nonbiometric", ModelVersion: "1", ModelFingerprint: strings.Repeat("a", 64)}
	first, err := enrollmentsecure.Seal(ctx, r, b, []byte("DUMMY_NOT_A_TEMPLATE"))
	if err != nil {
		t.Fatal(err)
	}
	next, err := r.Rotate()
	if err != nil || next == first.KeyVersion {
		t.Fatal("rotation failed")
	}
	second, err := enrollmentsecure.Seal(ctx, r, b, []byte("DUMMY_SECOND_PAYLOAD"))
	if err != nil || second.KeyVersion != next {
		t.Fatal("active version not rotated")
	}
	plain, err := enrollmentsecure.Open(ctx, r, b, first)
	if err != nil {
		t.Fatal("historical decrypt before revocation failed")
	}
	clear(plain)
	if r.Revoke(next) == nil {
		t.Fatal("active key revoked without rotation")
	}
	if err = r.Revoke(first.KeyVersion); err != nil {
		t.Fatal(err)
	}
	r.Close()
	reopened, err := OpenRing(DPAPIPersistent, root, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err = enrollmentsecure.Open(ctx, reopened, b, first); err == nil {
		t.Fatal("revoked generation resurrected")
	}
	tampered := second
	tampered.KeyVersion = first.KeyVersion
	if _, err = enrollmentsecure.Open(ctx, reopened, b, tampered); err == nil {
		t.Fatal("AAD/version substitution accepted")
	}
	plain, err = enrollmentsecure.Open(ctx, reopened, b, second)
	if err != nil {
		t.Fatal("restart decrypt failed")
	}
	clear(plain)
	target := filepath.Join(root, "versions", next, enrollmentsecure.Template+"-1.key")
	if err = os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if _, _, err = reopened.Active(ctx, enrollmentsecure.Template); err == nil {
		t.Fatal("key loss repaired/ignored")
	}
	if _, err = reopened.Rotate(); err == nil {
		t.Fatal("rotation silently repaired lost active key")
	}
}

func TestRingOperatorContentionFailsClosed(t *testing.T) {
	root := filepath.Join(t.TempDir(), "ring")
	r, err := ProvisionRing(DPAPIPersistent, root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	second, err := OpenRing(DPAPIPersistent, root, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	release, err := r.operatorLock()
	if err != nil {
		t.Fatal(err)
	}
	_, blocked := second.Rotate()
	release()
	if blocked == nil {
		t.Fatal("concurrent operator admitted")
	}
	if _, err = second.Rotate(); err != nil {
		t.Fatal("lock not released")
	}
}
func TestRingStateTamperAndMonotonicFloor(t *testing.T) {
	root := filepath.Join(t.TempDir(), "ring")
	r, err := ProvisionRing(DPAPIPersistent, root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	path := filepath.Join(root, "ring-state.json")
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Rotate(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = r.Active(context.Background(), enrollmentsecure.Template); err == nil {
		t.Fatal("in-process state rollback accepted")
	}
	if _, err = OpenRing(DPAPIPersistent, root, 2); err == nil {
		t.Fatal("trusted minimum revision ignored")
	}
	if err = os.WriteFile(path, []byte(`{"state":{},"mac":"00"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = OpenRing(DPAPIPersistent, root, 1); err == nil {
		t.Fatal("unauthenticated state accepted")
	}
}
