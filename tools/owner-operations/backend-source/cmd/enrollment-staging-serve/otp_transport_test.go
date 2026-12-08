package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/otpcode"
)

func TestUnifiedSMTPSelectionFailClosedWithoutSending(t *testing.T) {
	values := map[string]string{"SMTP_HOST": "localhost", "SMTP_PORT": "587", "SMTP_USERNAME": "sender@example.test", "SMTP_AUTH_SECRET": "dummy-only", "SMTP_FROM": "sender@example.test"}
	lookup := func(k string) (string, bool) { v, ok := values[k]; return v, ok }
	if s, err := stagingSMTPSender("outbox", false, false, func(string) (string, bool) { t.Error("outbox inspected SMTP config"); return "", false }); err != nil || s != nil {
		t.Fatal("outbox changed")
	}
	for _, tc := range []struct {
		mode                string
		secure, integration bool
	}{{"other", true, true}, {"smtp", false, true}, {"smtp", true, false}} {
		if _, err := stagingSMTPSender(tc.mode, tc.secure, tc.integration, lookup); err == nil {
			t.Fatal("unsafe SMTP mode accepted")
		}
	}
	if s, err := stagingSMTPSender("smtp", true, true, lookup); err != nil || s == nil {
		t.Fatal("valid sender configuration failed")
	}
	delete(values, "SMTP_AUTH_SECRET")
	if _, err := stagingSMTPSender("smtp", true, true, lookup); err == nil {
		t.Fatal("missing SMTP secret fell back to outbox")
	}
}

type unifiedSender struct{ code chan string }

func (s unifiedSender) Send(_ context.Context, _ string, code string) error {
	s.code <- code
	return nil
}

func TestUnifiedDisposableMailboxesAndNoOutboxFallback(t *testing.T) {
	for _, options := range []stagingOptions{{AdminEmail: "same@example.test", StudentEmail: "SAME@EXAMPLE.TEST"}, {StudentEmail: "bad\r\nheader"}} {
		if _, err := normalizeStagingOptions([]stagingOptions{options}); err == nil {
			t.Fatal("unsafe test identity accepted")
		}
	}
	sender := unifiedSender{make(chan string, 1)}
	s, err := newStaging(context.Background(), filepath.Join("..", "..", "migrations"), false, false, nil, 0, stagingOptions{Sender: sender, AdminEmail: "admin@example.test", StudentEmail: "student@example.test", LecturerEmail: "lecturer@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if s.otpPath != "" || s.admin.Email != "admin@example.test" || s.student.Email != "student@example.test" {
		t.Fatal("disposable options not applied")
	}
	if _, err = s.otp.Request(context.Background(), s.student.Email, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-sender.code:
		if !otpcode.Valid(code) {
			t.Fatal("OTP04 contract changed")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("selected sender not invoked")
	}
}
