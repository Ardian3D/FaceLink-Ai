package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/auth"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/emailotp"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/livetelemetry"
)

const testOrigin = "https://127.0.0.1:5181"

func liveHarness(t *testing.T) (*harnessAuth, *httptest.Server, *senderUji) {
	t.Helper()
	return liveHarnessProtocol(t, true)
}

// The operational access logger also wraps the writer and exposes Unwrap.
type liveTestWriter struct{ http.ResponseWriter }

func (w liveTestWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func liveHarnessProtocol(t *testing.T, h2 bool) (*harnessAuth, *httptest.Server, *senderUji) {
	t.Helper()
	h := newHarnessAuth(t)
	h.clk.Advance(time.Since(h.clk.Now()))
	sender := &senderUji{}
	live, err := NewLive(testOrigin, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := emailotp.NewObserved(h.db, h.clk, bytes.Repeat([]byte("k"), 32), sender, emailotp.DefaultPolicy(), live.Observe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	h.srv.Live, h.srv.EmailOTP = live, svc
	router := NewRouter(h.srv)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fixture/code" && os.Getenv("FACELINK_LIVE_BROWSER") != "" {
			if sender.jumlah() == 0 {
				w.WriteHeader(404)
				return
			}
			_, code := sender.terakhir(t)
			w.Header().Set("Cache-Control", "no-store")
			_, _ = io.WriteString(w, code)
			return
		}
		router.ServeHTTP(liveTestWriter{w}, r)
	}))
	server.EnableHTTP2 = h2
	server.Config.WriteTimeout = 20 * time.Second
	server.StartTLS()
	t.Cleanup(server.Close)
	jar, _ := cookiejar.New(nil)
	server.Client().Jar = jar
	return h, server, sender
}

func liveRequest(t *testing.T, server *httptest.Server, method, path, origin string, body any, cookies ...*http.Cookie) *http.Response {
	t.Helper()
	req := liveHTTP(t, method, server.URL+path, origin, body)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}
func liveHTTP(t *testing.T, method, url, origin string, body any) *http.Request {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}
func mustStatus(t *testing.T, r *http.Response, want int) {
	t.Helper()
	if r.StatusCode != want {
		raw, _ := io.ReadAll(r.Body)
		t.Fatalf("status %d want %d (%s)", r.StatusCode, want, raw)
	}
}
func loginLive(t *testing.T, h *harnessAuth, server *httptest.Server, sender *senderUji, email string) []*http.Cookie {
	t.Helper()
	req := liveRequest(t, server, "POST", livePrefix+"/otp/request", testOrigin, map[string]string{"email": email})
	mustStatus(t, req, 202)
	var body struct{ Data emailotp.Challenge }
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	h.tungguDelivery(body.Data.ChallengeID, "delivered")
	_, code := sender.terakhir(t)
	verified := liveRequest(t, server, "POST", livePrefix+"/otp/verify", testOrigin, map[string]string{"challenge_id": body.Data.ChallengeID, "code": code})
	mustStatus(t, verified, 204)
	for _, cookie := range verified.Cookies() {
		if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Domain != "" {
			t.Fatal("unsafe cookie")
		}
	}
	return verified.Cookies()
}
func TestLiveAuthSnapshotReplayLogout(t *testing.T) {
	h, server, sender := liveHarness(t)
	email := "live-admin@example.invalid"
	h.buatAkun(email, auth.RoleAdmin, auth.StatusActive)
	for _, role := range []auth.Role{auth.RoleMahasiswa, auth.RoleDosen} {
		guest := h.buatAkun(string(role)+"@example.invalid", role, auth.StatusActive)
		pair, err := h.srv.Sessions.Issue(context.Background(), guest, "fixture")
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/status", "/events"} {
			mustStatus(t, liveRequest(t, server, "GET", livePrefix+path, testOrigin, nil, &http.Cookie{Name: liveAccessCookie, Value: pair.AccessToken}), 403)
		}
	}
	mustStatus(t, liveRequest(t, server, "GET", livePrefix+"/status", testOrigin, nil), 401)
	wrong := liveRequest(t, server, "GET", livePrefix+"/status", "https://wrong.example", nil)
	mustStatus(t, wrong, 403)
	if wrong.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("wrong origin received CORS permission")
	}
	preflight := liveRequest(t, server, "OPTIONS", livePrefix+"/events", testOrigin, nil)
	mustStatus(t, preflight, 204)
	if preflight.Header.Get("Access-Control-Allow-Origin") != testOrigin {
		t.Fatal("missing exact CORS origin")
	}
	cookies := loginLive(t, h, server, sender, email)
	resp := liveRequest(t, server, "GET", livePrefix+"/status", testOrigin, nil)
	mustStatus(t, resp, 200)
	var view livetelemetry.Snapshot
	if err := json.NewDecoder(resp.Body).Decode(&view); err != nil || view.LastEventID == "" || view.Metrics["registeredUsers"] != 3 {
		t.Fatalf("invalid snapshot: %+v (%v)", view, err)
	}
	// Account event comes from a real successful application handler and committed SQLite action.
	req := liveHTTP(t, "POST", server.URL+"/api/v1/classes", testOrigin, map[string]string{"code": "OBS101", "title": "Telemetry test"})
	req.Header.Set("Authorization", "Bearer "+cookies[0].Value)
	created, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer created.Body.Close()
	mustStatus(t, created, 201)
	var class struct{ Data struct{ ID string } }
	if err := json.NewDecoder(created.Body).Decode(&class); err != nil || class.Data.ID == "" {
		t.Fatal("created class missing ID")
	}
	var sessionPayload struct{ Data auth.ClassSession }
	var cursor string
	for index := range 2 {
		before := view.LastEventID
		if index == 1 {
			before = cursor
			create := liveHTTP(t, "POST", server.URL+"/api/v1/sessions", testOrigin, map[string]any{
				"class_id": class.Data.ID, "title": "Isolated attendance", "closes_at": h.clk.Now().Add(time.Hour).UTC(),
			})
			create.Header.Set("Authorization", "Bearer "+cookies[0].Value)
			create.Header.Set("Idempotency-Key", ids.New())
			response, err := server.Client().Do(create)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			mustStatus(t, response, 201)
			if err := json.NewDecoder(response.Body).Decode(&sessionPayload); err != nil || sessionPayload.Data.ID == "" {
				t.Fatal("created session missing")
			}
		}
		request := liveHTTP(t, "GET", server.URL+livePrefix+"/events", testOrigin, nil)
		request.Header.Set("Last-Event-ID", before)
		stream, err := server.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		mustStatus(t, stream, 200)
		lines := bufio.NewScanner(stream.Body)
		var frame string
		for lines.Scan() {
			line := lines.Text()
			if strings.HasPrefix(line, "id: ") {
				cursor = strings.TrimPrefix(line, "id: ")
			}
			if strings.HasPrefix(line, "data: ") {
				frame = line
				break
			}
		}
		stream.Body.Close()
		stage := []string{"class_created", "session_created"}[index]
		if !strings.Contains(frame, stage) || strings.Contains(frame, email) || strings.Contains(frame, cookies[0].Value) {
			t.Fatal("SSE stage missing or sensitive data leaked")
		}
	}
	open := liveHTTP(t, "POST", server.URL+"/api/v1/sessions/"+sessionPayload.Data.ID+"/open", testOrigin, map[string]any{})
	open.Header.Set("Authorization", "Bearer "+cookies[0].Value)
	opened, err := server.Client().Do(open)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Body.Close()
	mustStatus(t, opened, 200)
	resnap := liveRequest(t, server, "GET", livePrefix+"/status", testOrigin, nil)
	mustStatus(t, resnap, 200)
	if err := json.NewDecoder(resnap.Body).Decode(&view); err != nil || view.Metrics["activeSessions"] != 1 ||
		view.Session == nil || !view.Session.Open || view.Session.Ref == sessionPayload.Data.ID {
		t.Fatal("missing or unsanitized active session snapshot")
	}
	for _, origin := range []string{"", "null", "https://wrong.example"} {
		mustStatus(t, liveRequest(t, server, "POST", livePrefix+"/logout", origin, map[string]any{}), 403)
	}
	mustStatus(t, liveRequest(t, server, "GET", livePrefix+"/status", testOrigin, nil), 200)
	mustStatus(t, liveRequest(t, server, "POST", livePrefix+"/logout", testOrigin, map[string]any{}), 204)
	mustStatus(t, liveRequest(t, server, "GET", livePrefix+"/status", testOrigin, nil, cookies[0]), 401)
}

func TestLiveAccessExpiryAndCursor(t *testing.T) {
	h, server, sender := liveHarness(t)
	email := "expiry-admin@example.invalid"
	h.buatAkun(email, auth.RoleAdmin, auth.StatusActive)
	cookies := loginLive(t, h, server, sender, email)
	req := liveHTTP(t, "GET", server.URL+livePrefix+"/events", testOrigin, nil)
	req.Header.Set("Last-Event-ID", "expired-0")
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	mustStatus(t, resp, 409)
	h.clk.Advance(61 * time.Minute)
	mustStatus(t, liveRequest(t, server, "GET", livePrefix+"/status", testOrigin, nil, cookies[0]), 401)
	mustStatus(t, liveRequest(t, server, "POST", livePrefix+"/logout", testOrigin, map[string]any{}, cookies[1]), 204)
}

func TestLiveHeartbeatAndRevocation(t *testing.T) {
	for _, major := range []int{1, 2} {
		t.Run(strconv.Itoa(major), func(t *testing.T) {
			t.Parallel()
			testLiveHeartbeat(t, major)
		})
	}
}

func testLiveHeartbeat(t *testing.T, major int) {
	h, server, sender := liveHarnessProtocol(t, major == 2)
	email := "heartbeat-admin@example.invalid"
	h.buatAkun(email, auth.RoleAdmin, auth.StatusActive)
	loginLive(t, h, server, sender, email)
	ctx, cancel := context.WithTimeout(context.Background(), 38*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+livePrefix+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", testOrigin)
	stream, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	mustStatus(t, stream, 200)
	lines := bufio.NewScanner(stream.Body)
	if stream.ProtoMajor != major {
		t.Fatalf("expected HTTP/%d, got %s", major, stream.Proto)
	}
	heartbeats := 0
	for lines.Scan() {
		if lines.Text() == ": heartbeat" {
			heartbeats++
			if heartbeats == 3 {
				break
			}
		}
	}
	if heartbeats != 3 {
		t.Fatal("stream did not survive the normal 20-second HTTP write timeout")
	}
	mustStatus(t, liveRequest(t, server, "POST", livePrefix+"/logout", testOrigin, map[string]any{}), 204)
	for lines.Scan() {
		if lines.Text() == ": heartbeat" {
			t.Fatal("stream stayed authorized after logout")
		}
	}
	if lines.Err() != nil || ctx.Err() != nil {
		t.Fatalf("revoked stream did not close: %v", lines.Err())
	}
}

func TestLiveBrowser(t *testing.T) {
	web := os.Getenv("FACELINK_LIVE_BROWSER")
	if web == "" {
		t.Skip("set FACELINK_LIVE_BROWSER to the dashboard directory")
	}
	h, server, _ := liveHarness(t)
	email := "browser-admin@example.invalid"
	user := h.buatAkun(email, auth.RoleAdmin, auth.StatusActive)
	pair, err := h.srv.Sessions.Issue(context.Background(), user, "browser fixture")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "tests/live-browser.mjs")
	cmd.Dir = web
	cmd.Env = append(os.Environ(), "LIVE_TEST_API="+server.URL, "LIVE_TEST_ADMIN="+pair.AccessToken, "LIVE_TEST_EMAIL="+email, "LIVE_TEST_PORT="+strconv.Itoa(5181))
	key, err := x509.MarshalPKCS8PrivateKey(server.TLS.Certificates[0].PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})
	pin := sha256.Sum256(server.Certificate().RawSubjectPublicKeyInfo)
	cmd.Env = append(cmd.Env, "LIVE_TEST_CERT="+string(cert), "LIVE_TEST_KEY="+string(pemKey), "LIVE_TEST_PIN="+base64.StdEncoding.EncodeToString(pin[:]))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("browser integration failed: %v\n%s", err, out)
	} else {
		t.Log(string(out))
	}
}
