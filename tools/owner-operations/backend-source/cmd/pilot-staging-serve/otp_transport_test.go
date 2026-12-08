package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/smtpemail"
)

func TestOTPTransportExplicitGate(t *testing.T) {
	if _, e := chooseOTPSender("private-outbox", "", "", filepath.Join(t.TempDir(), "outbox")); e != nil {
		t.Fatal("default")
	}
	for _, mode := range []string{"smtp", "smtp-dpapi", "automatic", ""} {
		if _, e := chooseOTPSender(mode, "", "", ""); e == nil {
			t.Fatal("unapproved transport")
		}
	}
}
func TestSMTPConfigurationOfflineOnly(t *testing.T) {
	p := filepath.Join(t.TempDir(), "backend-only.json")
	// Synthetic strings; constructor validation only. Never call Send.
	good := `{"host":"smtp.facelink.invalid","port":587,"username":"sender@facelink.invalid","auth_secret":"offline-not-an-operational-secret","from":"sender@facelink.invalid","reply_to":"","allowed_from_domains":[]}`
	if e := os.WriteFile(p, []byte(good), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := chooseOTPSender("smtp", p, "", ""); e == nil {
		t.Fatal("approval bypass")
	}
	s, e := chooseOTPSender("smtp", p, "OFFLINE-CONSTRUCTOR-TEST", "")
	if e != nil {
		t.Fatal("valid local config")
	}
	if _, ok := s.(*smtpemail.Sender); !ok {
		t.Fatal("silent fallback")
	}
	for _, v := range []string{`{}`, good + ` {}`, `{"type":"service_account","private_key":"dummy"}`, `{"host":"smtp.facelink.invalid","port":25}`} {
		if e := os.WriteFile(p, []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := chooseOTPSender("smtp", p, "OFFLINE-CONSTRUCTOR-TEST", ""); e == nil {
			t.Fatal("invalid config accepted")
		}
	}
}
