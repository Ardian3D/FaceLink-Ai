package pushnotify

import (
	"context"
	"encoding/json"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"net/http"
	"time"
)

type serviceTokens struct{ source oauth2.TokenSource }

func (s serviceTokens) AccessToken(ctx context.Context) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	t, e := s.source.Token()
	if e != nil {
		return "", ErrDenied
	}
	return t.AccessToken, nil
}

// No discovery of ambient ADC/gcloud credentials and no network in construction.
// The caller must separately approve reading this private service-account JSON.
func ApprovedServiceAccount(ctx context.Context, raw []byte, project string, approved bool) (AccessTokenSource, error) {
	if !approved || len(raw) > 65536 {
		return nil, ErrDenied
	}
	var meta struct {
		Type    string `json:"type"`
		Project string `json:"project_id"`
		URI     string `json:"token_uri"`
	}
	if json.Unmarshal(raw, &meta) != nil || meta.Type != "service_account" || meta.Project != project || meta.URI != "https://oauth2.googleapis.com/token" {
		return nil, ErrDenied
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	cfg, e := google.CredentialsFromJSON(context.WithValue(ctx, oauth2.HTTPClient, client), raw, "https://www.googleapis.com/auth/firebase.messaging")
	if e != nil {
		return nil, ErrDenied
	}
	return serviceTokens{cfg.TokenSource}, nil
}
