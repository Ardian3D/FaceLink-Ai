package config

import "testing"

func TestOTP04LimitsLoadedAndUnsafeValuesRejected(t *testing.T) {
	c, err := LoadFrom(envFrom(map[string]string{"FACELINK_OTP_RESEND_SECONDS": "120", "FACELINK_OTP_SENDS_PER_HOUR": "3", "FACELINK_OTP_FAILURES_PER_10_MINUTES": "3"}))
	if err != nil || c.OTPPolicy.ResendSeconds != 120 || c.OTPPolicy.SendsPerHour != 3 || c.OTPPolicy.FailuresPerTenMinutes != 3 {
		t.Fatal("policy not loaded")
	}
	for k, v := range map[string]string{"FACELINK_OTP_RESEND_SECONDS": "0", "FACELINK_OTP_SENDS_PER_HOUR": "6", "FACELINK_OTP_FAILURES_PER_10_MINUTES": "100"} {
		if _, err := LoadFrom(envFrom(map[string]string{k: v})); err == nil {
			t.Fatal("unsafe policy accepted")
		}
	}
}
