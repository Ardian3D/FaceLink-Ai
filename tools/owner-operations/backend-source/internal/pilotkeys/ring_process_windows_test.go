//go:build windows

package pilotkeys

import (
	"context"
	"encoding/json"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestRingSeparateProcessReopen(t *testing.T) {
	binding := enrollmentsecure.Binding{Purpose: enrollmentsecure.PendingPhoto, RecordID: "unit-record", PersonID: "unit-person", UserID: "unit-user", ConsentID: "unit-grant"}
	if os.Getenv("FACELINK_RING_UNIT_CHILD") == "1" {
		r, err := OpenRing(DPAPIPersistent, os.Getenv("FACELINK_RING_UNIT_ROOT"), 1)
		if err != nil {
			t.Fatal("child load failed")
		}
		defer r.Close()
		raw, err := os.ReadFile(os.Getenv("FACELINK_RING_UNIT_ENVELOPE"))
		if err != nil {
			t.Fatal("child fixture read failed")
		}
		var envelope enrollmentsecure.Envelope
		if json.Unmarshal(raw, &envelope) != nil {
			t.Fatal("child fixture invalid")
		}
		plain, err := enrollmentsecure.Open(context.Background(), r, binding, envelope)
		defer clear(plain)
		if err != nil || string(plain) != "NON_BIOMETRIC_PROCESS_RESTART" {
			t.Fatal("child decrypt failed")
		}
		return
	}
	fixture := t.TempDir()
	root := filepath.Join(fixture, "keys")
	r, err := ProvisionRing(DPAPIPersistent, root)
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := enrollmentsecure.Seal(context.Background(), r, binding, []byte("NON_BIOMETRIC_PROCESS_RESTART"))
	r.Close()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(fixture, "dummy-envelope.json")
	raw, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRingSeparateProcessReopen$")
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "PATH=" + os.Getenv("PATH"), "TEMP=" + os.Getenv("TEMP"), "TMP=" + os.Getenv("TMP"), "FACELINK_RING_UNIT_CHILD=1", "FACELINK_RING_UNIT_ROOT=" + root, "FACELINK_RING_UNIT_ENVELOPE=" + path}
	cmd.Dir = fixture
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err = cmd.Run(); err != nil {
		t.Fatal("isolated same-user process could not reopen protected key")
	}
}
