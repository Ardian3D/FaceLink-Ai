package emailotp

import (
	"errors"
	"strconv"
	"strings"
)

const MaxAttempts = 3

// Configurable limits may only tighten the reviewed defaults. OTP length and
// TTL are intentionally not configurable. All services default to this policy.
type Policy struct {
	ResendSeconds         int
	SendsPerHour          int
	FailuresPerTenMinutes int
	FaceLinkDomainOnly    bool
}

func DefaultPolicy() Policy {
	return Policy{ResendSeconds: 60, SendsPerHour: 5, FailuresPerTenMinutes: 6}
}

func (p Policy) permitsEmail(email string) bool {
	if !p.FaceLinkDomainOnly {
		return true
	}
	_, domain, ok := strings.Cut(email, "@")
	return ok && domain == "facelink.online"
}

func (p Policy) Validate() error {
	if p.ResendSeconds < 60 || p.ResendSeconds > 300 || p.SendsPerHour < 1 || p.SendsPerHour > 5 || p.FailuresPerTenMinutes < 3 || p.FailuresPerTenMinutes > 6 {
		return errors.New("OTP limits must stay within reviewed bounds")
	}
	return nil
}

func LoadPolicy(lookup func(string) (string, bool)) (Policy, error) {
	p := DefaultPolicy()
	for _, item := range []struct {
		name   string
		target *int
	}{
		{"FACELINK_OTP_RESEND_SECONDS", &p.ResendSeconds},
		{"FACELINK_OTP_SENDS_PER_HOUR", &p.SendsPerHour},
		{"FACELINK_OTP_FAILURES_PER_10_MINUTES", &p.FailuresPerTenMinutes},
	} {
		if value, ok := lookup(item.name); ok {
			n, err := strconv.Atoi(value)
			if err != nil {
				return Policy{}, errors.New("invalid OTP limit configuration")
			}
			*item.target = n
		}
	}
	return p, p.Validate()
}
