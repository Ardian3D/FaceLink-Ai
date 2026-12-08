package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOTP04SourceIPIgnoresSpoofedHeaders(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "https://localhost/api/v1/auth/email/request", nil)
	r.RemoteAddr = "192.0.2.9:4455"
	r.Header.Set("X-Forwarded-For", "198.51.100.5")
	r.Header.Set("X-Real-IP", "198.51.100.6")
	r.Header.Set("Forwarded", "for=198.51.100.7")
	if remoteOTPIP(r) != "192.0.2.9" {
		t.Fatal("untrusted forwarding header changed limiter identity")
	}
	r.RemoteAddr = "[2001:db8::1]:1234"
	if remoteOTPIP(r) != "2001:db8::1" {
		t.Fatal("IPv6 address not normalized")
	}
}
