package httpapi

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPhysicalUploadBodyDeadline(t *testing.T) {
	for _, deadline := range []time.Duration{10 * time.Second, 13 * time.Second} {
		t.Run(deadline.String(), func(t *testing.T) {
			t.Parallel()
			const declared = 9737
			afterRead := make(chan int, 1)
			stage := httptest.NewUnstartedServer(timeout(Server{Config: ServerConfig{RequestTimeout: 15 * time.Second}})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					w.Header().Set("Content-Length", "2")
					_, _ = io.WriteString(w, "OK")
					return
				}
				data, err := io.ReadAll(r.Body)
				afterRead <- len(data)
				if err != nil {
					// Model the race where Go cancels the request before the upload handler
					// can marshal the error. Middleware must still terminate explicitly.
					<-r.Context().Done()
					time.Sleep(50 * time.Millisecond)
					return
				}
				w.WriteHeader(http.StatusCreated)
			})))
			stage.Config.ReadHeaderTimeout = 5 * time.Second
			stage.Config.ReadTimeout = deadline
			stage.Config.WriteTimeout = 20 * time.Second
			stage.Config.IdleTimeout = 60 * time.Second
			stage.TLS = &tls.Config{MaxVersion: tls.VersionTLS12}
			stage.StartTLS()
			defer stage.Close()

			httpClient := stage.Client()
			tr := httpClient.Transport.(*http.Transport)
			roots := x509.NewCertPool()
			roots.AddCert(stage.Certificate())
			tr.TLSClientConfig = &tls.Config{RootCAs: roots, MaxVersion: tls.VersionTLS12}
			httpClient.Timeout = 17 * time.Second
			response, err := httpClient.Get(stage.URL + "/ready")
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.Copy(io.Discard, response.Body)
			response.Body.Close()

			reader, writer := io.Pipe()
			sent := make(chan struct{})
			go func() {
				defer close(sent)
				defer writer.Close()
				for _, n := range []int{4096, 4096, 1545} {
					if n == 1545 {
						time.Sleep(11 * time.Second)
					}
					if _, e := io.WriteString(writer, strings.Repeat("X", n)); e != nil {
						return
					}
				}
			}()
			defer func() { reader.Close(); <-sent }()
			req, err := http.NewRequest(http.MethodPost, stage.URL+"/api/v1/devices/test/captures/test", reader)
			if err != nil {
				t.Fatal(err)
			}
			req.ContentLength = declared
			req.Header.Set("Content-Type", "application/octet-stream")
			response, err = httpClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(response.Body)
			response.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			received := <-afterRead
			wantStatus, wantBytes := http.StatusBadRequest, 8192
			if deadline > 10*time.Second {
				wantStatus, wantBytes = http.StatusCreated, declared
			}
			if response.StatusCode != wantStatus || received != wantBytes ||
				(wantStatus == http.StatusBadRequest && (!strings.Contains(string(body), "INCOMPLETE_UPLOAD") || !response.Close)) {
				t.Fatal(fmt.Sprintf("deadline=%v status=%d received=%d close=%t body=%s", deadline, response.StatusCode, received, response.Close, body))
			}
			t.Logf("deadline=%v status=%d received=%d", deadline, response.StatusCode, received)
		})
	}
}

func TestCompleteUploadCancellationRequiresReceipt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finish := make(chan struct{})
	done := make(chan struct{})
	handler := timeout(Server{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		_, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		cancel()
		<-finish
	}))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/devices/test/captures/test", strings.NewReader("complete")).WithContext(ctx)
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, req)
	close(finish)
	<-done
	if out.Code != http.StatusServiceUnavailable || !strings.Contains(out.Body.String(), "UPLOAD_INTERRUPTED") {
		t.Fatalf("want ambiguous result requiring receipt, got %d %s", out.Code, out.Body.String())
	}
}
