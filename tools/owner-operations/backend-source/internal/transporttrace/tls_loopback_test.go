package transporttrace

import (
	"bytes"
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type safeLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *safeLog) Write(p []byte) (int, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.b.Write(p) }
func (l *safeLog) String() string              { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func TestActualVerifiedTLSAndHandshakeTimeout(t *testing.T) {
	logOutput := &safeLog{}
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer UNSAVED_TEST_SECRET" {
			t.Error("test header lost")
		}
		_, _ = io.WriteString(w, "UNSAVED_RESPONSE")
	}))
	backend.Listener = Wrap(backend.Listener, "127.0.0.1", logOutput)
	backend.Config.ErrorLog = log.New(Errors{Peer: "127.0.0.1", Output: logOutput}, "", 0)
	backend.Config.ReadHeaderTimeout = 200 * time.Millisecond
	backend.TLS = &tls.Config{MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12}
	backend.StartTLS()
	defer backend.Close()
	req, err := http.NewRequest("GET", backend.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer UNSAVED_TEST_SECRET")
	resp, err := backend.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	addr := strings.TrimPrefix(backend.URL, "https://")
	raw, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	end := time.Now().Add(3 * time.Second)
	for time.Now().Before(end) && !strings.Contains(logOutput.String(), "class=timeout") {
		time.Sleep(10 * time.Millisecond)
	}
	got := logOutput.String()
	for _, want := range []string{"dir=rx kind=handshake code=1", "dir=tx kind=handshake code=2", "kind=record code=23", "class=timeout"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
	if strings.Contains(got, "UNSAVED") {
		t.Fatal("application bytes leaked")
	}
}
