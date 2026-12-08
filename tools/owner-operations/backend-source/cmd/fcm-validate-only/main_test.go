package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type mockTransport func(*http.Request) (*http.Response, error)

func (m mockTransport) RoundTrip(r *http.Request) (*http.Response, error) { return m(r) }
func TestDryRunMandatory(t *testing.T) {
	b, _ := body("facelink-auth01-dryrun-" + strings.Repeat("a", 32))
	if !validDryRun(b) {
		t.Fatal("valid fixture")
	}
	for _, x := range [][]byte{bytes.Replace(b, []byte(`"validate_only":true`), []byte(`"validate_only":false`), 1), []byte(`{"message":{"topic":"production"}}`), []byte(`{"validate_only":true,"message":{"token":"NOT_A_REAL_TOKEN"}}`), append(b, []byte(`{}`)...)} {
		if validDryRun(x) {
			t.Fatal("unsafe payload")
		}
	}
}
func TestDefaultOFF(t *testing.T) {
	var b bytes.Buffer
	if run(nil, &b) != nil || !strings.Contains(b.String(), `"network_requests":0`) {
		t.Fatal("gate")
	}
}
func TestGuardRejectsRealSendBeforeTransport(t *testing.T) {
	calls := 0
	tr := &trace{next: mockTransport(func(*http.Request) (*http.Response, error) { calls++; return nil, nil })}
	r, _ := http.NewRequestWithContext(context.Background(), "POST", fcmURL, strings.NewReader(`{"validate_only":false}`))
	if _, e := tr.RoundTrip(r); e == nil || calls != 0 {
		t.Fatal("network escape")
	}
}
func TestRequestBudgetAndPrivacy(t *testing.T) {
	calls := 0
	tr := &trace{next: mockTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{}`)), Header: make(http.Header)}, nil
	})}
	p, _ := body("facelink-auth01-dryrun-" + strings.Repeat("a", 32))
	c := &http.Client{Transport: tr}
	if code, s, _ := validate(c, "OFFLINE_DUMMY_BEARER", p); code != 200 || s != "PASS" {
		t.Fatal("validation")
	}
	validate(c, "OFFLINE_DUMMY_BEARER", p)
	if calls != 1 {
		t.Fatal("request budget")
	}
}
func TestSanitizedError(t *testing.T) {
	s, r := summarize([]byte(`{"error":{"status":"PERMISSION_DENIED","message":"DO_NOT_OUTPUT","details":[{"reason":"SERVICE_DISABLED","metadata":{"secret":"DO_NOT_OUTPUT"}}]}}`))
	if s != "PERMISSION_DENIED" || r != "SERVICE_DISABLED" {
		t.Fatal("safe error")
	}
}
