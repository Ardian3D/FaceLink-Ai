package main

import (
	"errors"
	"strconv"
	"strings"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/emailotp"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/smtpemail"
)

// Only the disposable staging command can select this transport. No request,
// login or email is sent while configuring it. SMTP has no outbox fallback.
type stagingOptions struct {
	Sender                                  emailotp.Sender
	AdminEmail, StudentEmail, LecturerEmail string
	Policy                                  emailotp.Policy
}

func normalizeStagingOptions(input []stagingOptions) (stagingOptions, error) {
	opts := stagingOptions{AdminEmail: "admin.synthetic@campus.example", StudentEmail: "student.synthetic@campus.example", Policy: emailotp.DefaultPolicy()}
	if len(input) > 1 {
		return opts, errors.New("invalid staging options")
	}
	if len(input) == 1 {
		v := input[0]
		opts.Sender = v.Sender
		if v.AdminEmail != "" {
			opts.AdminEmail = v.AdminEmail
		}
		if v.StudentEmail != "" {
			opts.StudentEmail = v.StudentEmail
		}
		opts.LecturerEmail = v.LecturerEmail
		if v.Policy != (emailotp.Policy{}) {
			opts.Policy = v.Policy
		}
	}
	seen := map[string]bool{}
	for _, p := range []*string{&opts.AdminEmail, &opts.StudentEmail, &opts.LecturerEmail} {
		if *p == "" {
			continue
		}
		v, err := emailotp.NormalizeEmail(*p)
		if err != nil || seen[v] {
			return opts, errors.New("invalid or duplicate disposable account email")
		}
		seen[v] = true
		*p = v
	}
	return opts, opts.Policy.Validate()
}

func stagingSMTPSender(transport string, secure, integration bool, lookup func(string) (string, bool)) (emailotp.Sender, error) {
	if transport == "outbox" {
		return nil, nil
	}
	if transport != "smtp" || !secure || !integration {
		return nil, errors.New("SMTP requires explicit smtp transport and HTTPS integration staging")
	}
	get := func(k string) string { v, _ := lookup(k); return v }
	port, err := strconv.Atoi(get("SMTP_PORT"))
	if err != nil {
		return nil, errors.New("invalid SMTP configuration")
	}
	return smtpemail.New(smtpemail.Config{Host: get("SMTP_HOST"), Port: port, Username: get("SMTP_USERNAME"), AuthSecret: get("SMTP_AUTH_SECRET"), From: get("SMTP_FROM"), ReplyTo: get("SMTP_REPLY_TO"), AllowedFromDomains: strings.Split(get("SMTP_ALLOWED_FROM_DOMAINS"), ",")})
}
