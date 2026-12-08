package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollment"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentcv"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentfixture"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/iot"
)

type iotProcessor struct {
	run func(context.Context, []byte) (enrollment.ProcessingResult, error)
}

func (p iotProcessor) Manifest() enrollment.Manifest {
	return enrollment.Manifest{SyntheticOnly: true, ModelID: "unit", ModelVersion: "1", ModelChecksum: "test", DetectorID: "unit", DetectorVersion: "1", DetectorChecksum: "test", PipelineRevision: "unit"}
}
func (p iotProcessor) Process(ctx context.Context, jpeg []byte) (enrollment.ProcessingResult, error) {
	if p.run != nil {
		return p.run(ctx, jpeg)
	}
	v := make([]float32, 128)
	v[0] = 1
	return enrollment.ProcessingResult{Embedding: v, FaceCount: 1, Manifest: p.Manifest()}, nil
}
func iotHarness(t *testing.T, p enrollment.Processor) *harnessAuth {
	t.Helper()
	base, _ := filepath.Abs(filepath.Join("..", "..", "migrations"))
	combined, e := enrollmentfixture.PrepareMigrations(base, filepath.Join(t.TempDir(), "migrations"))
	if e != nil {
		t.Fatal(e)
	}
	return newHarnessAuthMigrations(t, combined, func(s *Server) {
		var e error
		s.IoT, e = iot.New(s.DB, s.Clock, p)
		if e != nil {
			t.Fatal(e)
		}
	})
}
func iotSend(h *harnessAuth, method, path, token string, body []byte, nonce, key string) responsUji {
	h.t.Helper()
	r := httptest.NewRequest(method, "https://localhost"+path, bytes.NewReader(body))
	r.Header.Set("Authorization", "Device "+token)
	if nonce != "" {
		r.Header.Set("X-Capture-Nonce", nonce)
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	if body != nil {
		r.Header.Set("Content-Type", "image/jpeg")
	}
	rec := httptest.NewRecorder()
	h.router.ServeHTTP(rec, r)
	out := responsUji{Status: rec.Code, Rec: rec}
	if rec.Body.Len() > 0 {
		if json.Unmarshal(rec.Body.Bytes(), &out.Body) != nil {
			h.t.Fatal("invalid response")
		}
	}
	return out
}
func iotJPEG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 160, 160)), nil) != nil {
		t.Fatal("encode")
	}
	return b.Bytes()
}
func iotAdminSend(h *harnessAuth, method, path string, body any, token string) responsUji {
	h.t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			h.t.Fatal(err)
		}
	}
	r := httptest.NewRequest(method, "https://localhost"+path, bytes.NewReader(raw))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.router.ServeHTTP(rec, r)
	out := responsUji{Status: rec.Code, Rec: rec}
	if rec.Body.Len() > 0 {
		if json.Unmarshal(rec.Body.Bytes(), &out.Body) != nil {
			h.t.Fatal("invalid Admin response")
		}
	}
	return out
}
func setupDevice(t *testing.T, h *harnessAuth) (string, string, string, string) {
	t.Helper()
	_, admin := h.adminPertama("iot-admin@campus.example")
	d := h.harapSukses(iotAdminSend(h, "POST", "/api/v1/devices", map[string]any{"display_name": "Synthetic camera", "kind": "esp32_cam"}, admin.Access), 201)
	id, token := d["id"].(string), d["device_token"].(string)
	class := coreClass(h, admin.Access, "IOT01")
	session := h.harapSukses(h.kirim("POST", "/api/v1/sessions", map[string]any{"class_id": class, "device_id": id, "title": "Camera test", "closes_at": h.clk.Now().Add(time.Hour)}, admin.Access), 201)["id"].(string)
	h.harapSukses(h.kirim("POST", "/api/v1/sessions/"+session+"/open", nil, admin.Access), 200)
	return admin.Access, id, token, session
}
func challenge(h *harnessAuth, id, token string) map[string]any {
	return h.harapSukses(iotSend(h, "POST", "/api/v1/devices/"+id+"/capture-challenges", token, nil, "", ""), 201)
}
func TestIOT01AuthenticationScopeReplayAndRevocation(t *testing.T) {
	h := iotHarness(t, iotProcessor{})
	admin, id, token, session := setupDevice(t, h)
	base := "/api/v1/devices/" + id
	for _, candidate := range []string{"", admin, strings.Repeat("x", 43)} {
		if r := iotSend(h, "POST", base+"/capture-challenges", candidate, nil, "", ""); r.Status != 401 {
			t.Fatal("device accepted user/invalid credentials")
		}
	}
	if r := iotSend(h, "POST", base+"/capture-challenges?person_id=forged", token, nil, "", ""); r.Status != 400 {
		t.Fatal("selector accepted")
	}
	c := challenge(h, id, token)
	cid, nonce := c["challenge_id"].(string), c["nonce"].(string)
	capture := base + "/captures/" + cid
	if c["session_id"] != session {
		t.Fatal("scope not server resolved")
	}
	if r := iotSend(h, "POST", capture, token, iotJPEG(t), strings.Repeat("z", 43), cid); r.Status != 401 {
		t.Fatal("wrong nonce accepted")
	}
	v := h.harapSukses(iotSend(h, "POST", capture, token, iotJPEG(t), nonce, cid), 200)
	if v["outcome"] != "EXTRACTED" || v["decision"] != "no_attendance" {
		t.Fatal("diagnostic response wrong")
	}
	if r := iotSend(h, "POST", capture, token, iotJPEG(t), nonce, cid); r.Status != 409 {
		t.Fatal("replay accepted")
	}
	h.harapSukses(iotSend(h, "GET", capture, token, nil, "", ""), 200)
	if n := h.hitung("SELECT count(*) FROM attendance_records"); n != 0 {
		t.Fatal("diagnostics wrote attendance")
	}
	if got := h.teksKolom("SELECT token_hash FROM devices WHERE id=?", id); got == token || len(got) != 64 {
		t.Fatal("raw token persisted")
	}
	rotated := h.harapSukses(iotAdminSend(h, "POST", base+"/rotate-token", nil, admin), 200)["device_token"].(string)
	if r := iotSend(h, "GET", capture, token, nil, "", ""); r.Status != 401 {
		t.Fatal("old credential survives rotation")
	}
	if response := iotAdminSend(h, "DELETE", base, nil, admin); response.Status != 409 {
		t.Fatal("open-session device revocation policy changed")
	}
	h.harapSukses(h.kirim("POST", "/api/v1/sessions/"+session+"/close", map[string]any{"reason": "Synthetic device closure"}, admin), 200)
	if response := iotAdminSend(h, "DELETE", base, nil, admin); response.Status != 204 {
		t.Fatal("revoke failed")
	}
	if r := iotSend(h, "GET", capture, rotated, nil, "", ""); r.Status != 401 {
		t.Fatal("revoked credential accepted")
	}
	for _, private := range []string{token, rotated, nonce, "Synthetic camera"} {
		if strings.Contains(h.logs.String(), private) {
			t.Fatal("private camera value leaked in logs")
		}
		for _, meta := range h.metadataAudit() {
			if strings.Contains(meta, private) {
				t.Fatal("private camera value leaked in audit")
			}
		}
	}
}
func TestIOT01ExpiryMalformedAndSessionClose(t *testing.T) {
	for _, mode := range []string{"expired", "invalid-jpeg", "oversized", "closed", "wrong-device"} {
		t.Run(mode, func(t *testing.T) {
			h := iotHarness(t, iotProcessor{})
			admin, id, token, session := setupDevice(t, h)
			c := challenge(h, id, token)
			cid, nonce := c["challenge_id"].(string), c["nonce"].(string)
			data := iotJPEG(t)
			want := 409
			switch mode {
			case "expired":
				h.clk.Advance(iot.ChallengeTTL)
			case "invalid-jpeg":
				data = []byte("not a JPEG")
				want = 422
			case "oversized":
				data = make([]byte, iot.MaxJPEG+1)
				want = 413
			case "closed":
				h.harapSukses(h.kirim("POST", "/api/v1/sessions/"+session+"/close", map[string]any{"reason": "Synthetic scope test"}, admin), 200)
			case "wrong-device":
				id = "11111111-1111-4111-8111-111111111111"
				want = 401
			}
			if r := iotSend(h, "POST", "/api/v1/devices/"+id+"/captures/"+cid, token, data, nonce, cid); r.Status != want {
				t.Fatalf("expected status %d, got %d", want, r.Status)
			}
			if n := h.hitung("SELECT count(*) FROM attendance_records"); n != 0 {
				t.Fatal("failure wrote attendance")
			}
		})
	}
}
func TestIOT01ConcurrentReplayRevocationDuringInferenceAndCleanup(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	allow := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(allow)
	vector := make([]float32, 128)
	vector[0] = 1
	var owned []byte
	p := iotProcessor{run: func(ctx context.Context, jpeg []byte) (enrollment.ProcessingResult, error) {
		owned = jpeg
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return enrollment.ProcessingResult{Embedding: vector, FaceCount: 1, Manifest: iotProcessor{}.Manifest()}, nil
	}}
	h := iotHarness(t, p)
	admin, id, token, session := setupDevice(t, h)
	c := challenge(h, id, token)
	cid, nonce := c["challenge_id"].(string), c["nonce"].(string)
	path := "/api/v1/devices/" + id + "/captures/" + cid
	var wg sync.WaitGroup
	wg.Add(1)
	var status int
	go func() { defer wg.Done(); status = iotSend(h, "POST", path, token, iotJPEG(t), nonce, cid).Status }()
	<-started
	if r := iotSend(h, "POST", path, token, iotJPEG(t), nonce, cid); r.Status != 409 {
		t.Fatal("concurrent replay accepted")
	}
	h.harapSukses(h.kirim("POST", "/api/v1/sessions/"+session+"/close", map[string]any{"reason": "Synthetic in-flight closure"}, admin), 200)
	if response := iotAdminSend(h, "DELETE", "/api/v1/devices/"+id, nil, admin); response.Status != 204 {
		t.Fatal("revoke failed")
	}
	allow()
	wg.Wait()
	if status != 401 {
		t.Fatal("in-flight result survived revocation")
	}
	for _, v := range vector {
		if v != 0 {
			t.Fatal("embedding retained")
		}
	}
	for _, v := range owned {
		if v != 0 {
			t.Fatal("canonical JPEG retained")
		}
	}
}
func TestIOT01AdminAndHTTPSGuards(t *testing.T) {
	h := iotHarness(t, iotProcessor{})
	admin, id, token, _ := setupDevice(t, h)
	if response := h.kirim("POST", "/api/v1/devices", map[string]any{"display_name": "HTTP blocked", "kind": "esp32_cam"}, admin); response.Status != 403 {
		t.Fatal("HTTP credential provisioning accepted")
	}
	_, student := h.undangDanMasuk(admin, "iot-student@campus.example", "Student", "mahasiswa")
	h.harapGalat(iotAdminSend(h, "POST", "/api/v1/devices", map[string]any{"display_name": "Forged", "kind": "esp32_cam"}, student.Access), 403, codeForbiddenRole)
	r := httptest.NewRequest("POST", "/api/v1/devices/"+id+"/capture-challenges", nil)
	r.Header.Set("Authorization", "Device "+token)
	rec := httptest.NewRecorder()
	h.router.ServeHTTP(rec, r)
	if rec.Code != 403 {
		t.Fatal("HTTP accepted")
	}
	for i := 0; i < 61; i++ {
		response := iotSend(h, "GET", "/api/v1/devices/"+id+"/captures/unknown", token, nil, "", "")
		if i == 60 && response.Status != 429 {
			t.Fatal("IP limiter missing")
		}
	}
}
func TestIOT01CancellationRestartAndOutstandingChallenge(t *testing.T) {
	started := make(chan struct{})
	vector := make([]float32, 128)
	vector[0] = 1
	p := iotProcessor{run: func(ctx context.Context, _ []byte) (enrollment.ProcessingResult, error) {
		close(started)
		<-ctx.Done()
		return enrollment.ProcessingResult{Embedding: vector}, ctx.Err()
	}}
	h := iotHarness(t, p)
	_, id, token, _ := setupDevice(t, h)
	c := challenge(h, id, token)
	cid, nonce := c["challenge_id"].(string), c["nonce"].(string)
	if response := iotSend(h, "POST", "/api/v1/devices/"+id+"/capture-challenges", token, nil, "", ""); response.Status != 409 {
		t.Fatal("outstanding challenge replaced")
	}
	ticket, e := h.srv.IoT.Authenticate(context.Background(), id, token)
	if e != nil {
		t.Fatal(e)
	}
	fresh, e := iot.New(h.db, h.clk, iotProcessor{})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = fresh.Capture(context.Background(), ticket, cid, nonce, iotJPEG(t)); e == nil {
		t.Fatal("challenge survived restart")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() { _, e := h.srv.IoT.Capture(ctx, ticket, cid, nonce, iotJPEG(t)); finished <- e }()
	<-started
	cancel()
	if e := <-finished; e == nil {
		t.Fatal("cancelled upload succeeded")
	}
	for _, v := range vector {
		if v != 0 {
			t.Fatal("cancelled inference retained embedding")
		}
	}
	if h.hitung("SELECT count(*) FROM attendance_records") != 0 {
		t.Fatal("cancellation wrote attendance")
	}
}

func TestIOT01RealHTTPSCameraIngressToYuNetSFace(t *testing.T) {
	python, engine, models, fixture := os.Getenv("FACELINK_CV_PYTHON"), os.Getenv("FACELINK_CV_ENGINE_DIR"), os.Getenv("FACELINK_CV_MODEL_DIR"), os.Getenv("FACELINK_SYNTHETIC_FIXTURE")
	if python == "" || engine == "" || models == "" || fixture == "" {
		t.Skip("local real-model prerequisites not set")
	}
	processor, e := enrollmentcv.New(python, engine, models)
	if e != nil {
		t.Fatal("real processor unavailable")
	}
	h := iotHarness(t, processor)
	_, id, token, _ := setupDevice(t, h)
	srv := httptest.NewTLSServer(h.router)
	defer srv.Close()
	client := srv.Client() // test-server CA is explicitly trusted; TLS verification stays enabled.
	transport := client.Transport.(*http.Transport)
	if transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("TLS verification bypassed")
	}
	wrongHost := transport.Clone()
	wrongHost.TLSClientConfig.ServerName = "wrong.invalid"
	wrongClient := &http.Client{Transport: wrongHost, Timeout: time.Second}
	if response, err := wrongClient.Get(srv.URL + "/api/v1/healthz"); err == nil {
		response.Body.Close()
		t.Fatal("wrong TLS hostname accepted")
	}
	wrongHost.CloseIdleConnections()
	send := func(path string, body []byte, nonce, key string) responsUji {
		r, e := http.NewRequest("POST", srv.URL+path, bytes.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		r.Header.Set("Authorization", "Device "+token)
		if body != nil {
			r.Header.Set("Content-Type", "image/jpeg")
		}
		r.Header.Set("X-Capture-Nonce", nonce)
		r.Header.Set("Idempotency-Key", key)
		response, e := client.Do(r)
		if e != nil {
			t.Fatal("verified HTTPS failed")
		}
		defer response.Body.Close()
		out := responsUji{Status: response.StatusCode}
		if json.NewDecoder(response.Body).Decode(&out.Body) != nil {
			t.Fatal("invalid real response")
		}
		return out
	}
	base := "/api/v1/devices/" + id
	c := h.harapSukses(send(base+"/capture-challenges", nil, "", ""), 201)
	cid, nonce := c["challenge_id"].(string), c["nonce"].(string)
	data, e := os.ReadFile(fixture)
	if e != nil {
		t.Fatal(e)
	}
	defer clear(data)
	hash := sha256.Sum256(data)
	if hex.EncodeToString(hash[:]) != "cf572a3ef381f4b52087c9dac062d0af4da6ca352b1e55742674a1c308e6cabe" {
		t.Fatal("nonhuman fixture provenance mismatch")
	}
	result := h.harapSukses(send(base+"/captures/"+cid, data, nonce, cid), 200)
	if result["outcome"] != "EXTRACTED" || result["decision"] != "no_attendance" {
		t.Fatal("real diagnostic extraction failed")
	}
	if h.hitung("SELECT count(*) FROM attendance_records") != 0 || h.hitung("SELECT count(*) FROM face_templates") != 0 {
		t.Fatal("ingress created biometric or attendance records")
	}
}
