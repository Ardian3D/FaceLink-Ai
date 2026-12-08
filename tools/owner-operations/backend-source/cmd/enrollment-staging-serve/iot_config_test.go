package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestFINAL01GeneratedStagingCertificateValidatesBothOrigins(t *testing.T) {
	dir := os.Getenv("FACELINK_FINAL01_TLS_DIR")
	if dir == "" {
		t.Skip("local final certificate not configured")
	}
	root, err := os.ReadFile(filepath.Join(dir, "dev-ca.pem"))
	if err != nil {
		t.Fatal("test CA unavailable")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(root) {
		t.Fatal("test CA invalid")
	}
	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "server.pem"), filepath.Join(dir, "server-key.pem"))
	if err != nil {
		t.Fatal("server key pair invalid")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal("leaf invalid")
	}
	manifest, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal("manifest unavailable")
	}
	var config struct {
		LAN string `json:"lan_ip"`
	}
	if json.Unmarshal(manifest, &config) != nil {
		t.Fatal("manifest invalid")
	}
	for _, host := range []string{"localhost", "127.0.0.1", config.LAN} {
		if host != "" {
			if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: host}); err != nil {
				t.Fatal("configured origin failed certificate validation")
			}
		}
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "wrong.invalid"}); err == nil {
		t.Fatal("wrong origin accepted")
	}
}

func TestFINAL01AdditionalLoopbackIsExplicitAndTLSOnly(t *testing.T) {
	for _, row := range []struct {
		primary, extra                    string
		enabled, explicit, insecure, want bool
	}{
		{"127.0.0.1:0", "", false, false, false, true},
		{"192.168.1.50:0", "127.0.0.1:0", true, true, false, true},
		{"192.168.1.50:0", "127.0.0.1:0", true, false, false, false},
		{"192.168.1.50:0", "127.0.0.1:0", true, true, true, false},
		{"192.168.1.50:0", "0.0.0.0:0", true, true, false, false},
		{"127.0.0.1:0", "127.0.0.1:0", true, true, false, false},
	} {
		if got := iotLoopbackAllowed(row.primary, row.extra, row.enabled, row.explicit, row.insecure); got != row.want {
			t.Fatal("additional origin guard mismatch")
		}
	}
}

func TestFINAL01SameServerSupportsTwoVerifiedTLSOrigins(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			t.Error("TLS lost")
		}
		w.Write([]byte("same-staging-state"))
	}))
	defer srv.Close()
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	extra := tls.NewListener(raw, srv.TLS)
	done := make(chan error, 1)
	go func() { done <- srv.Config.Serve(extra) }()
	for _, origin := range []string{srv.URL, "https://" + extra.Addr().String()} {
		response, err := srv.Client().Get(origin)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil || string(body) != "same-staging-state" {
			t.Fatal("origins diverged")
		}
	}
	// httptest.Close owns only its primary listener; the application uses
	// http.Server.Shutdown/Close, which must close both tracked listeners.
	if err := srv.Config.Close(); err != nil {
		t.Fatal(err)
	}
	srv.Close()
	if err := <-done; err != http.ErrServerClosed {
		t.Fatal("extra listener did not stop")
	}
}

func TestIOT01PrivateLANIsExplicitAndHTTPSOnly(t *testing.T) {
	for _, row := range []struct {
		addr                              string
		enabled, explicit, insecure, want bool
	}{
		{"127.0.0.1:0", false, false, false, true}, {"192.168.1.50:8845", true, true, false, true},
		{"192.168.1.50:8845", true, false, false, false}, {"192.168.1.50:8845", false, true, false, false},
		{"192.168.1.50:8845", true, true, true, false}, {"0.0.0.0:8845", true, true, false, false},
		{"8.8.8.8:8845", true, true, false, false}, {"[::]:8845", true, true, false, false},
	} {
		if got := iotListenAllowed(row.addr, row.enabled, row.explicit, row.insecure); got != row.want {
			t.Fatalf("listen guard mismatch for %s", row.addr)
		}
	}
}
