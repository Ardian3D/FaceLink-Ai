package pushnotify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type mockAccess struct{}

func (mockAccess) AccessToken(context.Context) (string, error) {
	return "OFFLINE_OAUTH_PLACEHOLDER", nil
}
func TestFCMOfflineResponseMatrixAndPrivacy(t *testing.T) {
	const event = "11111111-1111-4111-8111-111111111111"
	const binding = "22222222-2222-4222-8222-222222222222"
	cases := []struct {
		name                string
		status              int
		body                string
		accepted, permanent bool
		code                string
	}{
		{"accepted", 200, `{"name":"projects/facelink-offline/messages/offline-test"}`, true, false, "FCM_ACCEPTED"},
		{"expired", 404, `{"error":{"details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"UNREGISTERED"}]}}`, false, true, "UNREGISTERED"},
		{"malformed-response", 200, `not-json`, false, false, "INVALID_RESPONSE"},
		{"transient", 503, `{"error":{"status":"UNAVAILABLE"}}`, false, false, "PROVIDER_ERROR"},
		{"generic-invalid-argument", 400, `{"error":{"status":"INVALID_ARGUMENT"}}`, false, true, "PROVIDER_ERROR"},
		{"invalid-token", 400, `{"error":{"details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"INVALID_ARGUMENT"}]}}`, false, true, "INVALID_TOKEN"},
		{"auth-configuration", 401, `{"error":{"status":"UNAUTHENTICATED"}}`, false, false, "AUTH_CONFIG_NOT_READY"},
		{"wrong-project", 403, `{"error":{"details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"SENDER_ID_MISMATCH"}]}}`, false, true, "SENDER_ID_MISMATCH"},
		{"redirect-refused", 302, `{}`, false, false, "PROVIDER_ERROR"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			transport := roundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Scheme != "https" || r.URL.Host != "fcm.googleapis.com" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer OFFLINE_OAUTH_PLACEHOLDER" {
					t.Fatal("HTTP contract")
				}
				raw, e := io.ReadAll(r.Body)
				if e != nil {
					t.Fatal(e)
				}
				var body map[string]any
				if json.Unmarshal(raw, &body) != nil {
					t.Fatal("invalid request")
				}
				message := body["message"].(map[string]any)
				if _, ok := message["notification"]; ok {
					t.Fatal("OS display bypass")
				}
				data := message["data"].(map[string]any)
				encoded, ok := data["body"].(string)
				if len(data) != 1 || !ok {
					t.Fatal("Expo transport wrapper or payload privacy")
				}
				var eventData map[string]string
				if json.Unmarshal([]byte(encoded), &eventData) != nil ||
					len(eventData) != 3 || eventData["event_id"] != event ||
					eventData["binding_id"] != binding || eventData["version"] != "1" {
					t.Fatal("opaque event contract")
				}
				android := message["android"].(map[string]any)
				if len(android) != 2 || android["priority"] != "high" || android["ttl"] != "86400s" {
					t.Fatal("Android delivery policy or native auto-display")
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Retry-After": []string{"12"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			f, e := NewFCM("facelink-offline", mockAccess{}, transport, true)
			if e != nil {
				t.Fatal(e)
			}
			r := f.Send(context.Background(), strings.Repeat("T", 100), Payload{event, binding, "1"})
			if r.Accepted != tc.accepted || r.Permanent != tc.permanent || r.Code != tc.code || calls != 1 {
				t.Fatal("response classification", r.Code)
			}
			if tc.status == 503 && r.RetryAfter.Seconds() != 12 {
				t.Fatal("Retry-After ignored")
			}
		})
	}
}
func TestFCMNoAmbientCredentialOrUnapprovedTransport(t *testing.T) {
	if _, e := NewFCM("facelink-offline", mockAccess{}, nil, false); e == nil {
		t.Fatal("unapproved sender")
	}
	if _, e := ApprovedServiceAccount(context.Background(), []byte(`{"type":"authorized_user"}`), "facelink-offline", true); e == nil {
		t.Fatal("ambient user credentials accepted")
	}
	if _, e := ApprovedServiceAccount(context.Background(), []byte(`{"type":"service_account","project_id":"facelink-offline","token_uri":"https://untrusted.invalid/token"}`), "facelink-offline", true); e == nil {
		t.Fatal("credential exfiltration endpoint accepted")
	}
}
