// fcm-auth-smoke never sends an FCM message. Default OFF; explicit offline check
// constructs the approved credential loader without requesting an OAuth token.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pushnotify"
)

const project = "facelink-ai-36230"
const account = "facelink-fcm-sender@facelink-ai-36230.iam.gserviceaccount.com"

type privateConfig struct {
	Project string `json:"firebase_project_id"`
	Account string `json:"service_account_email_expected"`
	Path    string `json:"service_account_path_backend_only"`
	SHA     string `json:"credential_sha256_expected"`
	SID     string `json:"runtime_sid_expected"`
	Human   bool   `json:"human_enabled"`
	Package string `json:"push_package"`
}

func boundedRead(p string) ([]byte, error) {
	info, e := os.Lstat(p)
	if e != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("PRIVATE_FILE_REFUSED")
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, errors.New("PRIVATE_FILE_REFUSED")
	}
	defer f.Close()
	s, e := f.Stat()
	if e != nil || !s.Mode().IsRegular() || s.Size() > 65536 {
		return nil, errors.New("PRIVATE_FILE_REFUSED")
	}
	b, e := io.ReadAll(io.LimitReader(f, 65537))
	if e != nil || len(b) > 65536 {
		return nil, errors.New("PRIVATE_FILE_REFUSED")
	}
	return b, nil
}
func configured(ctx context.Context, file string) (pushnotify.AccessTokenSource, error) {
	root := filepath.Join(os.Getenv("LOCALAPPDATA"), "FaceLinkAI", "BackendPrivate", "FCM", project)
	expected := filepath.Join(root, "backend.private.json")
	actual, e := filepath.Abs(file)
	if e != nil || !strings.EqualFold(actual, expected) {
		return nil, errors.New("PRIVATE_CONFIG_SCOPE")
	}
	raw, e := boundedRead(actual)
	if e != nil {
		return nil, e
	}
	defer clear(raw)
	var c privateConfig
	if json.Unmarshal(raw, &c) != nil || c.Project != project || c.Account != account || c.Human || c.Package != "ai.facelink.app" {
		return nil, errors.New("PRIVATE_CONFIG_IDENTITY")
	}
	who, e := user.Current()
	if e != nil || who.Uid != c.SID {
		return nil, errors.New("RUNTIME_IDENTITY")
	}
	if !strings.EqualFold(c.Path, filepath.Join(root, "fcm-service-account.json")) {
		return nil, errors.New("CREDENTIAL_SCOPE")
	}
	b, e := boundedRead(c.Path)
	if e != nil {
		return nil, e
	}
	defer clear(b)
	digest := sha256.Sum256(b)
	if hex.EncodeToString(digest[:]) != c.SHA {
		return nil, errors.New("CREDENTIAL_INTEGRITY")
	}
	var meta struct {
		Type    string `json:"type"`
		Project string `json:"project_id"`
		Email   string `json:"client_email"`
		URI     string `json:"token_uri"`
	}
	if json.Unmarshal(b, &meta) != nil || meta.Type != "service_account" || meta.Project != project || meta.Email != account || meta.URI != "https://oauth2.googleapis.com/token" {
		return nil, errors.New("CREDENTIAL_IDENTITY")
	}
	return pushnotify.ApprovedServiceAccount(ctx, b, project, true)
}
func run(args []string, w io.Writer) error {
	flags := flag.NewFlagSet("fcm-auth-smoke", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	offline := flags.Bool("offline-check", false, "local constructor/integrity check only")
	auth := flags.String("approved-auth-smoke", "", "explicit future OAuth test approval reference")
	device := flags.String("device-approval-reference", "", "future approved device-test reference")
	file := flags.String("private-config", "", "backend-only private configuration path")
	if flags.Parse(args) != nil {
		return errors.New("ARGUMENTS_REFUSED")
	}
	if !*offline && *auth == "" {
		_, e := fmt.Fprintln(w, `{"state":"OFF","network_requested":false,"FCM_messages_sent":0,"human_enabled":false}`)
		return e
	}
	if *auth != "" && (*offline || len(strings.TrimSpace(*auth)) < 6 || len(strings.TrimSpace(*device)) < 6) {
		return errors.New("AUTH_AND_DEVICE_APPROVAL_REQUIRED")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	tokens, e := configured(ctx, *file)
	if e != nil {
		return e
	}
	if *offline {
		_, e = fmt.Fprintln(w, `{"state":"OFFLINE_CREDENTIAL_LOADER_PASS","network_requested":false,"FCM_messages_sent":0,"human_enabled":false}`)
		return e
	}
	token, e := tokens.AccessToken(ctx)
	if e != nil || token == "" {
		return errors.New("AUTHENTICATED_TOKEN_CHECK_FAILED")
	}
	token = ""
	_, e = fmt.Fprintln(w, `{"state":"OAUTH_TOKEN_ACQUIRED_NOT_LOGGED","FCM_messages_sent":0,"IAM_send_permission":"NOT_PROVEN","physical_delivery":"NOT_TESTED","human_enabled":false}`)
	return e
}
func main() {
	if run(os.Args[1:], os.Stdout) != nil {
		fmt.Fprintln(os.Stderr, "FCM_AUTH_PREFLIGHT_REFUSED; no credential/token values emitted")
		os.Exit(1)
	}
}
