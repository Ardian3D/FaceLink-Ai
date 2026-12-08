package pilotkeys

import (
	"bytes"
	"context"
	"errors"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"os"
	"path/filepath"
	"testing"
)

func TestUnselectedPolicyCannotProvisionOrOpen(t *testing.T) {
	root := filepath.Join(t.TempDir(), "not-created")
	if _, err := Open(Unset, root); err == nil {
		t.Fatal("default policy enabled")
	}
	if Provision(Unset, root) == nil {
		t.Fatal("default provision enabled")
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("unselected policy wrote disk")
	}
	if _, err := Open(Disposable, root); err == nil {
		t.Fatal("disposable pretends persistence")
	}
}
func TestDisposableManagedKeyDestructionAndNoRecovery(t *testing.T) {
	ctx := context.Background()
	keys, err := Open(Disposable, "")
	if err != nil {
		t.Fatal(err)
	}
	b := enrollmentsecure.Binding{Purpose: enrollmentsecure.PendingPhoto, RecordID: "dummy-record", PersonID: "dummy-person", UserID: "dummy-user", ConsentID: "dummy-consent"}
	payload := []byte("NON_BIOMETRIC_TEST_BYTES")
	sealed, err := enrollmentsecure.Seal(ctx, keys, b, payload)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := enrollmentsecure.Open(ctx, keys, b, sealed)
	if err != nil || !bytes.Equal(plain, payload) {
		t.Fatal("roundtrip failed")
	}
	clear(plain)
	managed := keys.memory[enrollmentsecure.PendingPhoto]
	callerCopy, err := keys.ByVersion(ctx, enrollmentsecure.PendingPhoto, "1")
	if err != nil {
		t.Fatal(err)
	}
	defer clear(callerCopy)
	keys.Close()
	keys.Close()
	if !bytes.Equal(managed, make([]byte, 32)) {
		t.Fatal("managed key bytes were not cleared")
	}
	// Deliberately prove the limit: closing the provider cannot wipe a copy
	// already held by a caller. Human crypto-erasure must drain those owners too.
	if bytes.Equal(callerCopy, make([]byte, 32)) {
		t.Fatal("caller ownership contract changed")
	}
	if _, err = enrollmentsecure.Open(ctx, keys, b, sealed); !errors.Is(err, enrollmentsecure.ErrUnavailable) {
		t.Fatal("managed key survived close")
	}
	fresh, err := Open(Disposable, "")
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if _, err = enrollmentsecure.Open(ctx, fresh, b, sealed); err == nil {
		t.Fatal("new lifetime recovered old ciphertext")
	}
}
func TestPersistentRestartKeyLossAndNoAutomaticReplacement(t *testing.T) {
	root := filepath.Join(t.TempDir(), "pilot-keys")
	ctx := context.Background()
	if _, err := Open(DPAPIPersistent, root); err == nil {
		t.Fatal("load provisioned automatically")
	}
	if err := Provision(DPAPIPersistent, root); err != nil {
		t.Fatal(err)
	}
	first, err := Open(DPAPIPersistent, root)
	if err != nil {
		t.Fatal(err)
	}
	b := enrollmentsecure.Binding{Purpose: enrollmentsecure.PendingPhoto, RecordID: "dummy", PersonID: "person", UserID: "user", ConsentID: "consent"}
	env, err := enrollmentsecure.Seal(ctx, first, b, []byte("DUMMY_NOT_A_FACE"))
	if err != nil {
		t.Fatal(err)
	}
	first.Close()
	second, err := Open(DPAPIPersistent, root)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	plain, err := enrollmentsecure.Open(ctx, second, b, env)
	if err != nil || string(plain) != "DUMMY_NOT_A_FACE" {
		t.Fatal("same-user restart recovery failed")
	}
	clear(plain)
	keyFile := filepath.Join(root, enrollmentsecure.PendingPhoto+"-1.key")
	if err = os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	if _, err = enrollmentsecure.Open(ctx, second, b, env); !errors.Is(err, enrollmentsecure.ErrUnavailable) {
		t.Fatal("key loss did not fail closed")
	}
	if _, err = Open(DPAPIPersistent, root); err == nil {
		t.Fatal("lost key repaired")
	}
	if Provision(DPAPIPersistent, root) == nil {
		t.Fatal("partial key set overwritten")
	}
	if _, err = os.Stat(keyFile); !os.IsNotExist(err) {
		t.Fatal("lost key recreated")
	}
	if _, err = second.ByVersion(ctx, enrollmentsecure.Template, "2"); err == nil {
		t.Fatal("unsupported rotation version accepted")
	}
}
