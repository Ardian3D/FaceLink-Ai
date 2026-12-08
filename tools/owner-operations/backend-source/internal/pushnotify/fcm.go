package pushnotify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var safeCode = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
var projectName = regexp.MustCompile(`^[a-z][a-z0-9-]{4,61}[a-z0-9]$`)

type AccessTokenSource interface {
	AccessToken(context.Context) (string, error)
}
type FCM struct {
	project string
	client  *http.Client
	tokens  AccessTokenSource
}

// Constructor is an explicit live approval boundary; never reads ADC/global env.
// Tests inject an in-memory RoundTripper; no live request is made by construction.
func NewFCM(project string, tokens AccessTokenSource, transport http.RoundTripper, approved bool) (*FCM, error) {
	if !approved || !projectName.MatchString(project) || tokens == nil {
		return nil, ErrDenied
	}
	if transport == nil {
		transport = &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 5 * time.Second, IdleConnTimeout: 30 * time.Second, MaxIdleConns: 4}
	}
	return &FCM{project, &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, tokens}, nil
}
func (f *FCM) Send(ctx context.Context, token string, p Payload) SendResult {
	if !uuid.MatchString(p.EventID) || !uuid.MatchString(p.BindingID) || p.Version != "1" || !validToken(token) {
		return SendResult{Permanent: true, Code: "INVALID_PAYLOAD"}
	}
	access, e := f.tokens.AccessToken(ctx)
	if e != nil {
		return SendResult{Code: "OAUTH_UNAVAILABLE"}
	}
	// Expo Android maps data.body to dataString for headless tasks and decodes
	// it as content.data for foreground listeners. Keep the visible title and
	// message absent so presentation still requires local authorization.
	eventJSON, e := json.Marshal(p)
	if e != nil {
		return SendResult{Permanent: true, Code: "INVALID_PAYLOAD"}
	}
	body, e := json.Marshal(map[string]any{"message": map[string]any{
		"token": token, "data": map[string]string{"body": string(eventJSON)},
		"android": map[string]any{"priority": "high", "ttl": "86400s"},
	}})
	if e != nil {
		return SendResult{Permanent: true, Code: "INVALID_PAYLOAD"}
	}
	defer clear(body)
	req, e := http.NewRequestWithContext(ctx, "POST", "https://fcm.googleapis.com/v1/projects/"+f.project+"/messages:send", bytes.NewReader(body))
	if e != nil {
		return SendResult{Code: "TRANSPORT_ERROR"}
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", "application/json")
	res, e := f.client.Do(req)
	req.Header.Del("Authorization")
	if e != nil {
		return SendResult{Code: "TRANSPORT_ERROR"}
	}
	defer res.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(res.Body, 16385))
	defer clear(raw)
	if e != nil || len(raw) > 16384 {
		return SendResult{Code: "INVALID_RESPONSE"}
	}
	var v struct {
		Name  string `json:"name"`
		Error struct {
			Status  string `json:"status"`
			Details []struct {
				Type      string `json:"@type"`
				ErrorCode string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return SendResult{Code: "INVALID_RESPONSE"}
	}
	if res.StatusCode == 200 && strings.HasPrefix(v.Name, "projects/"+f.project+"/messages/") {
		return SendResult{Accepted: true, Code: "FCM_ACCEPTED"}
	}
	code := "PROVIDER_ERROR"
	for _, d := range v.Error.Details {
		if d.Type == "type.googleapis.com/google.firebase.fcm.v1.FcmError" && safeCode.MatchString(d.ErrorCode) {
			code = d.ErrorCode
		}
	}
	if code == "INVALID_ARGUMENT" {
		return SendResult{Permanent: true, Code: "INVALID_TOKEN"}
	}
	if code == "UNREGISTERED" || code == "SENDER_ID_MISMATCH" {
		return SendResult{Permanent: true, Code: code}
	}
	// INVALID_ARGUMENT is not blindly treated as invalid token: payload/config may
	// be wrong. Never purge registrations based on a generic HTTP400 alone.
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return SendResult{Code: "AUTH_CONFIG_NOT_READY", RetryAfter: time.Minute}
	}
	if res.StatusCode == 400 || res.StatusCode == 404 {
		return SendResult{Permanent: true, Code: code}
	}
	delay := time.Duration(0)
	if n, e := strconv.Atoi(res.Header.Get("Retry-After")); e == nil && n > 0 {
		delay = time.Duration(min(n, 3600)) * time.Second
	} else if at, e := http.ParseTime(res.Header.Get("Retry-After")); e == nil {
		delay = time.Until(at)
		if delay < 0 {
			delay = 0
		}
	}
	return SendResult{Code: code, RetryAfter: delay}
}
