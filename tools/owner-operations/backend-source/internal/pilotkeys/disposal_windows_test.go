//go:build windows

package pilotkeys

import (
	"bytes"
	"context"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"os"
	"path/filepath"
	"testing"
)

// Demonstrates disposal ONLY of fresh test-owned wrapped files after providers
// are closed. This is not a public delete API or policy selection/secure-erase claim.
func TestFreshDPAPIPurposeSeparationAndClosedPilotKeyDisposal(t *testing.T) {
	root := filepath.Join(t.TempDir(), "fresh-ring")
	r, e := ProvisionRing(DPAPIPersistent, root)
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	version, photo, e := r.Active(ctx, enrollmentsecure.PendingPhoto)
	if e != nil {
		t.Fatal(e)
	}
	defer clear(photo)
	_, template, e := r.Active(ctx, enrollmentsecure.Template)
	if e != nil || bytes.Equal(photo, template) {
		t.Fatal("purpose keys not separated")
	}
	defer clear(template)
	for _, purpose := range []string{enrollmentsecure.PendingPhoto, enrollmentsecure.Template} {
		wrapped, e := os.ReadFile(filepath.Join(root, "versions", version, purpose+"-1.key"))
		if e != nil || bytes.Contains(wrapped, photo) || bytes.Contains(wrapped, template) {
			t.Fatal("wrapped storage exposed raw key")
		}
	}
	r.Close()
	clear(photo)
	clear(template)
	// Operator precondition: workers stopped, no required ciphertext references,
	// no biometric backup retained. In this test no payload/DB was created at all.
	for _, purpose := range []string{enrollmentsecure.PendingPhoto, enrollmentsecure.Template} {
		if e = os.Remove(filepath.Join(root, "versions", version, purpose+"-1.key")); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = OpenRing(DPAPIPersistent, root, 1); e == nil {
		t.Fatal("disposed generation reopened")
	}
	if _, e = ProvisionRing(DPAPIPersistent, root); e == nil {
		t.Fatal("disposed root silently repaired")
	}
	// Root state/control key deliberately remains; external copies and SSD/OS
	// recovery are NOT tested and must never be labeled cryptographic erasure.
}
