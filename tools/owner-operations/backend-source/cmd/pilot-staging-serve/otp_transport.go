package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/emailotp"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/smtpdpapi"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/smtpemail"
)

var errOTPConfiguration = errors.New("OTP_TRANSPORT_CONFIGURATION_REFUSED")

// Explicit approved backend-only configuration. Never fallback from real SMTP to
// an outbox that the Android user cannot receive. No SMTP connection here.
func chooseOTPSender(mode, file, approval, outbox string) (emailotp.Sender, error) {
	if mode == "resend-dpapi" {
		if file != "" || len(strings.TrimSpace(approval)) < 6 {
			return nil, errOTPConfiguration
		}
		c, err := smtpdpapi.ReadResend()
		if err != nil {
			return nil, errOTPConfiguration
		}
		return smtpemail.New(c)
	}
	if mode == "private-outbox" && file == "" && approval == "" {
		return &privateOutbox{path: outbox}, nil
	}
	if mode == "smtp-dpapi" && len(strings.TrimSpace(approval)) >= 6 && file != "" {
		c, e := smtpdpapi.ReadReference(file)
		if e != nil {
			return nil, errOTPConfiguration
		}
		return smtpemail.New(c) // Constructor only; Send requires a later user OTP request.
	}
	if mode != "smtp" || len(strings.TrimSpace(approval)) < 6 || file == "" {
		return nil, errOTPConfiguration
	}
	info, e := os.Lstat(file)
	if e != nil || !info.Mode().IsRegular() || info.Size() < 2 || info.Size() > 65536 {
		return nil, errOTPConfiguration
	}
	raw, e := os.ReadFile(file)
	if e != nil || len(raw) > 65536 {
		return nil, errOTPConfiguration
	}
	defer clear(raw)
	var v struct {
		Host     string   `json:"host"`
		Port     int      `json:"port"`
		Username string   `json:"username"`
		Secret   string   `json:"auth_secret"`
		From     string   `json:"from"`
		ReplyTo  string   `json:"reply_to"`
		Allowed  []string `json:"allowed_from_domains"`
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if d.Decode(&v) != nil {
		return nil, errOTPConfiguration
	}
	var extra any
	if d.Decode(&extra) != io.EOF || strings.Contains(v.Secret, "REPLACE_") {
		return nil, errOTPConfiguration
	}
	sender, e := smtpemail.New(smtpemail.Config{Host: v.Host, Port: v.Port, Username: v.Username, AuthSecret: v.Secret, From: v.From, ReplyTo: v.ReplyTo, AllowedFromDomains: v.Allowed})
	if e != nil {
		return nil, errOTPConfiguration
	}
	return sender, nil
}
