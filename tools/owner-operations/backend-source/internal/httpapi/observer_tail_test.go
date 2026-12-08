package httpapi

import (
	"bufio"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/transporttrace"
)

func TestPhysicalUploadObserverKnownTail(t *testing.T) {
	payload := make([]byte, 9737)
	for i := range payload {
		payload[i] = byte(i*31 + 7)
	}
	want := sha256.Sum256(payload)
	for _, cfg := range []struct {
		name    string
		delay   time.Duration
		status  int
		records int
		tail    bool
	}{
		{"complete", 0, 201, 2, true},
		{"delayed_beyond_read_deadline", 350 * time.Millisecond, 400, 2, false},
	} {
		t.Run(cfg.name, func(t *testing.T) {
			lines := make(chan string, 128)
			lamp := traceLog(lines)
			received := make(chan int, 1)
			srv := httptest.NewUnstartedServer(timeout(Server{Config: ServerConfig{RequestTimeout: 2 * time.Second}})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					fmt.Fprint(w, "OK")
					return
				}
				data, err := io.ReadAll(r.Body)
				received <- len(data)
				if err != nil {
					<-r.Context().Done()
					time.Sleep(30 * time.Millisecond)
					return
				}
				if sha256.Sum256(data) != want {
					w.WriteHeader(422)
					return
				}
				w.WriteHeader(201)
			})))
			srv.Config.ReadTimeout = 220 * time.Millisecond
			srv.Config.ReadHeaderTimeout = 180 * time.Millisecond
			srv.Config.WriteTimeout = 2 * time.Second
			srv.Listener = transporttrace.Wrap(srv.Listener, "127.0.0.1", &lamp)
			suites := []uint16{tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256, tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256}
			srv.TLS = &tls.Config{MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12, CipherSuites: suites}
			srv.StartTLS()
			roots := x509.NewCertPool()
			roots.AddCert(srv.Certificate())
			conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), &tls.Config{MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12, RootCAs: roots, CipherSuites: suites, DynamicRecordSizingDisabled: true})
			if err != nil {
				srv.Close()
				t.Fatal(err)
			}
			defer srv.Close()
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(2 * time.Second))
			rd := bufio.NewReader(conn)
			io.WriteString(conn, "GET /status HTTP/1.1\r\nHost: localhost\r\n\r\n")
			res, err := http.ReadResponse(rd, &http.Request{Method: "GET"})
			if err != nil {
				t.Fatal(err)
			}
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
			fmt.Fprintf(conn, "POST /api/v1/devices/probe/captures/probe HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/octet-stream\r\nContent-Length: %d\r\n\r\n", len(payload))
			if _, err = conn.Write(payload[:4096]); err != nil {
				t.Fatal(err)
			}
			if _, err = conn.Write(payload[4096:8192]); err != nil {
				t.Fatal(err)
			}
			if cfg.delay == 0 {
				if _, err = conn.Write(payload[8192:]); err != nil {
					t.Fatal(err)
				}
			} else {
				time.Sleep(cfg.delay)
			}
			res, err = http.ReadResponse(rd, &http.Request{Method: "POST"})
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil || res.StatusCode != cfg.status {
				t.Fatalf("status=%d body=%q err=%v", res.StatusCode, body, err)
			}
			size := <-received
			if (cfg.tail && size != len(payload)) || (!cfg.tail && size != 8192) {
				t.Fatalf("read %d bytes", size)
			}
			records, tail := 0, false
			for len(lines) > 0 {
				line := <-lines
				if strings.Contains(line, "dir=rx kind=record code=23 bytes=4120 ") {
					records++
				}
				if strings.Contains(line, "dir=rx kind=record code=23 bytes=1569 ") {
					tail = true
				}
			}
			if records != cfg.records || tail != cfg.tail {
				t.Fatalf("record count %d tail %t", records, tail)
			}
			t.Logf("cipher=%s plaintext=%d full_records=%d tail_record=%t status=%d", tls.CipherSuiteName(conn.ConnectionState().CipherSuite), size, records, tail, res.StatusCode)
		})
	}
}

type traceLog chan string

func (l *traceLog) Write(p []byte) (int, error) {
	select {
	case *l <- string(p):
	default:
	}
	return len(p), nil
}
