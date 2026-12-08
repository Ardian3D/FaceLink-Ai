package emailotp

import "testing"

func TestFaceLinkDomainOnly(t *testing.T) {
	policy := DefaultPolicy()
	policy.FaceLinkDomainOnly = true
	for _, tc := range []struct {
		email string
		ok    bool
	}{
		{" Demo@FaceLink.Online ", true},
		{"demo@auth.facelink.online", false},
		{"demo@facelink.online.invalid", false},
		{"demo@example.test", false},
	} {
		email, err := NormalizeEmail(tc.email)
		if err != nil || policy.permitsEmail(email) != tc.ok {
			t.Fatalf("unexpected eligibility for %q", tc.email)
		}
	}
}
