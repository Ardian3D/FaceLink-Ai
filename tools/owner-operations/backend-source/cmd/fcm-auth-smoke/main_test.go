package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestDefaultNoCredentialReadOrNetwork(t *testing.T) {
	var b bytes.Buffer
	if e := run(nil, &b); e != nil || !strings.Contains(b.String(), `"network_requested":false`) {
		t.Fatal("OFF gate")
	}
}
func TestRejectAuthWithoutDeviceApproval(t *testing.T) {
	var b bytes.Buffer
	if e := run([]string{"-approved-auth-smoke", "NOT-A-LIVE-APPROVAL", "-private-config", "not-read"}, &b); e == nil {
		t.Fatal("device gate")
	}
	if b.Len() != 0 {
		t.Fatal("unexpected output")
	}
}
func TestRejectConflictingModes(t *testing.T) {
	var b bytes.Buffer
	if e := run([]string{"-offline-check", "-approved-auth-smoke", "NOT-A-LIVE-APPROVAL", "-device-approval-reference", "NOT-A-LIVE-APPROVAL"}, &b); e == nil {
		t.Fatal("mode gate")
	}
}
func TestRejectCredentialPathOutsidePrivateRoot(t *testing.T) {
	var b bytes.Buffer
	if e := run([]string{"-offline-check", "-private-config", "never-read-config.json"}, &b); e == nil {
		t.Fatal("private path gate")
	}
}
