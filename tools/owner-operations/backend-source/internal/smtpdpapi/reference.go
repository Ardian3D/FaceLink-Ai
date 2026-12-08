// Package smtpdpapi reuses the existing Windows CurrentUser SMTP secret in RAM.
// No plaintext password file, environment variable, network connection or log.
package smtpdpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/smtpemail"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var errRef = errors.New("SMTP_DPAPI_CONFIGURATION_REFUSED")

// ReadResend uses the dedicated Owner DPAPI blob in the backend private area.
// The provider, sender and domain are pinned to the approved deployment.
func ReadResend() (smtpemail.Config, error) {
	var zero smtpemail.Config
	root := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(root) {
		return zero, errRef
	}
	protected, err := read(filepath.Join(root, "FaceLinkAI", "BackendPrivate", "SMTP", "resend-auth", "smtp-auth.dpapi"))
	if err != nil {
		return zero, errRef
	}
	defer clear(protected)
	plain, err := unprotect(protected)
	if err != nil {
		return zero, errRef
	}
	defer clear(plain)
	secret := string(plain)
	if !strings.HasPrefix(secret, "re_") || len(secret) > 256 {
		return zero, errRef
	}
	c := smtpemail.Config{
		Host: "smtp.resend.com", Port: 587, Username: "resend", AuthSecret: secret,
		From: "noreply@auth.facelink.online", AllowedFromDomains: []string{"auth.facelink.online"},
	}
	if c.Validate() != nil {
		return zero, errRef
	}
	return c, nil
}

func read(p string) ([]byte, error) {
	s, e := os.Lstat(p)
	if e != nil || !s.Mode().IsRegular() || s.Size() > 65536 {
		return nil, errRef
	}
	b, e := os.ReadFile(p)
	if e != nil || len(b) > 65536 {
		return nil, errRef
	}
	return b, nil
}
func ReadReference(file string) (smtpemail.Config, error) {
	var zero smtpemail.Config
	b, e := read(file)
	if e != nil {
		return zero, errRef
	}
	defer clear(b)
	var ref struct {
		Type   string `json:"type"`
		Config string `json:"config_file"`
		Secret string `json:"secret_file"`
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if d.Decode(&ref) != nil {
		return zero, errRef
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return zero, errRef
	}
	root := filepath.Join(os.Getenv("LOCALAPPDATA"), "FaceLink", "secrets")
	if ref.Type != "WINDOWS_DPAPI_CURRENT_USER" || !strings.EqualFold(ref.Config, filepath.Join(root, "smtp.config.json")) || !strings.EqualFold(ref.Secret, filepath.Join(root, "smtp-auth.secret")) {
		return zero, errRef
	}
	b, e = read(ref.Config)
	if e != nil {
		return zero, errRef
	}
	defer clear(b)
	var old struct {
		Host              string   `json:"host"`
		Port              int      `json:"port"`
		Username          string   `json:"username"`
		From              string   `json:"from"`
		ReplyTo           string   `json:"replyTo"`
		Allowed           []string `json:"allowedFromDomains"`
		IgnoredOTPKeyPath string   `json:"otpKeyPath"`
	}
	if json.Unmarshal(bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf}), &old) != nil {
		return zero, errRef
	}
	protected, e := read(ref.Secret)
	if e != nil {
		return zero, errRef
	}
	defer clear(protected)
	plain, e := unprotect(protected)
	if e != nil {
		return zero, errRef
	}
	defer clear(plain)
	c := smtpemail.Config{Host: old.Host, Port: old.Port, Username: old.Username, AuthSecret: string(plain), From: old.From, ReplyTo: old.ReplyTo, AllowedFromDomains: old.Allowed}
	if c.Validate() != nil {
		return zero, errRef
	}
	return c, nil
}
