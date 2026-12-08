package httpapi

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentcv"
)

func TestIOT02DeniedAuditIsBoundedAndContainsNoClientIdentifiers(t *testing.T) {
	h := iotHarness(t, iotProcessor{})
	_, id, token, _ := setupDevice(t, h)
	base := "/api/v1/devices/" + id
	if r := iotSend(h, "POST", base+"/capture-challenges", "", nil, "", ""); r.Status != 401 {
		t.Fatal("unauthenticated request accepted")
	}
	c := challenge(h, id, token)
	cid, nonce := c["challenge_id"].(string), c["nonce"].(string)
	path := base + "/captures/" + cid
	if r := iotSend(h, "POST", path, token, []byte("broken JPEG"), nonce, cid); r.Status != 422 {
		t.Fatal("malformed JPEG accepted")
	}
	if r := iotSend(h, "POST", path, token, iotJPEG(t), nonce, cid); r.Status != 409 {
		t.Fatal("consumed malformed-image challenge replay accepted")
	}
	if h.hitung("SELECT count(*) FROM audit_events WHERE action='device.request.denied' AND result='failure' AND actor_type='system' AND actor_id IS NULL AND entity_id IS NULL") != 3 {
		t.Fatal("missing or misattributed denial audit")
	}
	for _, meta := range h.metadataAudit() {
		for _, secret := range []string{token, nonce, "broken JPEG"} {
			if strings.Contains(meta, secret) {
				t.Fatal("private request content persisted")
			}
		}
	}
	// Exhausting the IP budget rejects requests without amplifying audit writes.
	for i := 0; i < 70; i++ {
		iotSend(h, "POST", base+"/capture-challenges", "", nil, "", "")
	}
	before := h.hitung("SELECT count(*) FROM audit_events WHERE action='device.request.denied'")
	if before > 60 {
		t.Fatal("denial audit exceeds ingress budget")
	}
	if r := iotSend(h, "POST", base+"/capture-challenges", "", nil, "", ""); r.Status != 429 {
		t.Fatal("IP limiter bypassed")
	}
	if h.hitung("SELECT count(*) FROM audit_events WHERE action='device.request.denied'") != before {
		t.Fatal("rate-limited traffic amplified SQLite writes")
	}
}

func TestIOT02StandaloneSimulatorVerifiedHTTPS(t *testing.T) {
	python, engine, models, fixture := os.Getenv("FACELINK_CV_PYTHON"), os.Getenv("FACELINK_CV_ENGINE_DIR"), os.Getenv("FACELINK_CV_MODEL_DIR"), os.Getenv("FACELINK_SYNTHETIC_FIXTURE")
	if python == "" || engine == "" || models == "" || fixture == "" {
		t.Skip("local real-model prerequisites not set")
	}
	processor, err := enrollmentcv.New(python, engine, models)
	if err != nil {
		t.Fatal("real processor unavailable")
	}
	h := iotHarness(t, processor)
	_, id, token, _ := setupDevice(t, h)
	var posts, reads atomic.Int32
	// Lose the upload response after successful processing, as on a broken Wi-Fi
	// connection. The simulator must reconcile with GET, not upload a second JPEG.
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/captures/") {
			if r.Method == "POST" {
				posts.Add(1)
				recorder := httptest.NewRecorder()
				h.router.ServeHTTP(recorder, r)
				connection, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					connection.Close()
				}
				return
			}
			reads.Add(1)
		}
		h.router.ServeHTTP(w, r)
	}))
	defer srv.Close()
	dir := t.TempDir()
	ca, credentials := filepath.Join(dir, "ca.pem"), filepath.Join(dir, "private.json")
	if os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600) != nil {
		t.Fatal("test CA unavailable")
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "..", "scripts", "iot02_simulator.py"))
	if err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, credential, origin string, wantExit int, wantResult string) {
		t.Helper()
		private, _ := json.Marshal(map[string]string{"device_id": id, "device_token": credential})
		if os.WriteFile(credentials, private, 0600) != nil {
			t.Fatal("private simulator credentials unavailable")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, python, "-B", script, "--base-url", origin, "--ca", ca, "--credentials-file", credentials, "--jpeg", fixture)
		output, err := command.CombinedOutput()
		exit := 0
		if err != nil {
			if failure, ok := err.(*exec.ExitError); ok {
				exit = failure.ExitCode()
			} else {
				t.Fatal("simulator could not execute")
			}
		}
		var result map[string]any
		if json.Unmarshal(output, &result) != nil || exit != wantExit || result["result"] != wantResult {
			t.Fatal("unexpected simulator result (private subprocess output withheld)")
		}
		for _, secret := range []string{token, credential, id} {
			if strings.Contains(string(output), secret) {
				t.Fatal("simulator leaked private credentials/identifier")
			}
		}
	}
	t.Run("real_yunet_sface_response_loss_reconciled", func(t *testing.T) { run(t, token, srv.URL, 0, "PASS") })
	t.Run("wrong_device_token", func(t *testing.T) { run(t, strings.Repeat("z", 43), srv.URL, 1, "REJECTED") })
	t.Run("plaintext_refused", func(t *testing.T) { run(t, token, strings.Replace(srv.URL, "https:", "http:", 1), 2, "FAILED") })
	if posts.Load() != 1 || reads.Load() != 1 {
		t.Fatal("response loss did not use exactly one POST and one GET")
	}
	if h.hitung("SELECT count(*) FROM audit_events WHERE action='device.capture.processed'") != 1 || h.hitung("SELECT count(*) FROM attendance_records") != 0 || h.hitung("SELECT count(*) FROM face_templates") != 0 {
		t.Fatal("simulator extraction audit or no-attendance contract violated")
	}
	if h.teksKolom("PRAGMA journal_mode") != "wal" {
		t.Fatal("disposable database not in WAL mode")
	}
	srv.Close()
	t.Run("connection_refused_no_retry", func(t *testing.T) { run(t, token, srv.URL, 2, "FAILED") })
}
