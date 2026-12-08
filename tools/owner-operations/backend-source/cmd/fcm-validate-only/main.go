// Dedicated AUTH01 validator. No real-send mode exists. Never logs credentials,
// token, assertion, headers, registration tokens, or raw provider response bodies.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"time"

	"golang.org/x/oauth2"
)

const fcmURL = "https://fcm.googleapis.com/v1/projects/" + project + "/messages:send"

var safeCode = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)

type trace struct {
	next                                           http.RoundTripper
	OAuthRequests, FCMRequests, OAuthHTTP, FCMHTTP int
}

func (t *trace) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != "POST" || r.URL.Scheme != "https" || r.URL.User != nil || r.URL.RawQuery != "" || r.URL.Fragment != "" {
		return nil, errors.New("TARGET_REFUSED")
	}
	switch r.URL.String() {
	case "https://oauth2.googleapis.com/token":
		if t.OAuthRequests >= 1 {
			return nil, errors.New("OAUTH_REQUEST_BUDGET")
		}
		t.OAuthRequests++
	case fcmURL:
		if t.FCMRequests >= 1 {
			return nil, errors.New("FCM_REQUEST_BUDGET")
		}
		if r.GetBody == nil {
			return nil, errors.New("BODY_GUARD")
		}
		body, e := r.GetBody()
		if e != nil {
			return nil, errors.New("BODY_GUARD")
		}
		b, e := io.ReadAll(io.LimitReader(body, 8193))
		body.Close()
		if e != nil || len(b) > 8192 || !validDryRun(b) {
			return nil, errors.New("REAL_DELIVERY_FORBIDDEN")
		}
		t.FCMRequests++
	default:
		return nil, errors.New("TARGET_REFUSED")
	}
	res, e := t.next.RoundTrip(r)
	if res != nil {
		if r.URL.String() == fcmURL {
			t.FCMHTTP = res.StatusCode
		} else {
			t.OAuthHTTP = res.StatusCode
		}
	}
	return res, e
}
func validDryRun(b []byte) bool {
	var v struct {
		ValidateOnly *bool `json:"validate_only"`
		Message      struct {
			Topic string            `json:"topic"`
			Data  map[string]string `json:"data"`
		} `json:"message"`
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&v) != nil || v.ValidateOnly == nil || !*v.ValidateOnly {
		return false
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return false
	}
	return regexp.MustCompile(`^facelink-auth01-dryrun-[a-f0-9]{32}$`).MatchString(v.Message.Topic) && len(v.Message.Data) == 2 && v.Message.Data["kind"] == "AUTH01_DRY_RUN" && v.Message.Data["version"] == "1"
}
func body(topic string) ([]byte, error) {
	return json.Marshal(map[string]any{"validate_only": true, "message": map[string]any{"topic": topic, "data": map[string]string{"kind": "AUTH01_DRY_RUN", "version": "1"}}})
}

type result struct {
	State          string `json:"state"`
	Project        string `json:"project_id"`
	Account        string `json:"service_account_email"`
	OAuthHTTP      int    `json:"oauth_http"`
	OAuthRequests  int    `json:"oauth_requests"`
	OAuth          string `json:"oauth_result"`
	OAuthError     string `json:"oauth_error_code,omitempty"`
	FCMHTTP        int    `json:"fcm_http"`
	FCMRequests    int    `json:"fcm_requests"`
	FCM            string `json:"fcm_result"`
	ErrorStatus    string `json:"fcm_error_status,omitempty"`
	ErrorReason    string `json:"fcm_error_reason,omitempty"`
	ValidateOnly   bool   `json:"validate_only"`
	Target         string `json:"target_type"`
	RealDeliveries int    `json:"real_deliveries"`
	Human          bool   `json:"human_enabled"`
}

func summarize(raw []byte) (string, string) {
	var v struct {
		Error struct {
			Status  string `json:"status"`
			Details []struct {
				Reason string `json:"reason"`
				Code   string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return "INVALID_RESPONSE", ""
	}
	s, r := "", ""
	if safeCode.MatchString(v.Error.Status) {
		s = v.Error.Status
	}
	for _, d := range v.Error.Details {
		if safeCode.MatchString(d.Reason) {
			r = d.Reason
		} else if safeCode.MatchString(d.Code) {
			r = d.Code
		}
	}
	return s, r
}
func validate(client *http.Client, token string, payload []byte) (int, string, string) {
	if token == "" || !validDryRun(payload) {
		return 0, "LOCAL_GUARD_REFUSED", ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "POST", fcmURL, bytes.NewReader(payload))
	if e != nil {
		return 0, "LOCAL_GUARD_REFUSED", ""
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, e := client.Do(req)
	req.Header.Del("Authorization")
	if e != nil {
		return 0, "TRANSPORT_ERROR", ""
	}
	defer res.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(res.Body, 16385))
	defer clear(raw)
	if e != nil || len(raw) > 16384 {
		return res.StatusCode, "INVALID_RESPONSE", ""
	}
	if res.StatusCode == 200 {
		return 200, "PASS", ""
	}
	s, r := summarize(raw)
	return res.StatusCode, s, r
}
func run(args []string, w io.Writer) error {
	f := flag.NewFlagSet("fcm-validate-only", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	approval := f.String("approval-reference", "", "explicit AUTH01 approval")
	file := f.String("private-config", "", "protected private configuration path")
	if f.Parse(args) != nil {
		return errors.New("ARGUMENTS")
	}
	if *approval != "FL-FCM-AUTH01" {
		_, e := fmt.Fprintln(w, `{"state":"OFF","network_requests":0,"real_deliveries":0,"human_enabled":false}`)
		return e
	}
	tr := &trace{next: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second, MaxIdleConns: 2, IdleConnTimeout: 10 * time.Second}}
	client := &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg, e := configured(ctx, *file, client)
	if e != nil {
		return errors.New("PRIVATE_PREFLIGHT_REFUSED")
	}
	r := result{State: "AUTH01_COMPLETE", Project: project, Account: account, OAuth: "FAILED", FCM: "NOT_RUN", ValidateOnly: true, Target: "random_isolated_topic_no_registration_token", RealDeliveries: 0}
	token, e := cfg.TokenSource.Token()
	r.OAuthHTTP = tr.OAuthHTTP
	r.OAuthRequests = tr.OAuthRequests
	if e != nil {
		r.OAuthError = "TOKEN_REQUEST_FAILED"
		var ret *oauth2.RetrieveError
		if errors.As(e, &ret) && safeCode.MatchString(ret.ErrorCode) {
			r.OAuthError = ret.ErrorCode
		}
		return json.NewEncoder(w).Encode(r)
	}
	if token == nil || token.AccessToken == "" {
		r.OAuthError = "EMPTY_TOKEN"
		return json.NewEncoder(w).Encode(r)
	}
	r.OAuth = "PASS"
	nonce := make([]byte, 16)
	if _, e = rand.Read(nonce); e != nil {
		return errors.New("RANDOM_TARGET_FAILED")
	}
	payload, e := body("facelink-auth01-dryrun-" + hex.EncodeToString(nonce))
	if e != nil || !validDryRun(payload) {
		return errors.New("PAYLOAD_GUARD")
	}
	code, status, reason := validate(client, token.AccessToken, payload)
	token.AccessToken = ""
	clear(payload)
	r.FCMHTTP = code
	r.FCMRequests = tr.FCMRequests
	r.FCM = status
	if status != "PASS" {
		r.ErrorStatus = status
		r.ErrorReason = reason
	}
	return json.NewEncoder(w).Encode(r)
}
func main() {
	if run(os.Args[1:], os.Stdout) != nil {
		fmt.Fprintln(os.Stderr, "AUTH01_REFUSED; no secret values emitted")
		os.Exit(1)
	}
}
