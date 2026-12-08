package smtpdpapi

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRefRejectsArbitraryCredentialPaths(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ref.json")
	os.WriteFile(p, []byte(`{"type":"WINDOWS_DPAPI_CURRENT_USER","config_file":"not-read","secret_file":"not-read"}`), 0600)
	if _, e := ReadReference(p); e == nil {
		t.Fatal("scope")
	}
}
func TestRefRejectsUnknownAndTrailingFields(t *testing.T) {
	for _, b := range []string{`{"type":"WINDOWS_DPAPI_CURRENT_USER","auth_secret":"OFFLINE_DUMMY"}`, `{} {}`} {
		p := filepath.Join(t.TempDir(), "ref.json")
		os.WriteFile(p, []byte(b), 0600)
		if _, e := ReadReference(p); e == nil {
			t.Fatal("strict reference")
		}
	}
}
