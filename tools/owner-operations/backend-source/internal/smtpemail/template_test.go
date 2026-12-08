package smtpemail

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// All values in this file are fixed dummy data, never live challenges.
const dummyCode = "0427"

func assertMessage(t *testing.T, raw string) {
	t.Helper()
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal("invalid mail message")
	}
	if msg.Header.Get("Subject") != "Kode masuk FaceLink AI" || msg.Header.Get("From") != "smtp-sender@example.test" || msg.Header.Get("To") != "recipient@example.test" || msg.Header.Get("Reply-To") != "support@example.test" {
		t.Fatal("mail headers changed")
	}
	kind, p, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/related" {
		t.Fatal("missing related container")
	}
	related := multipart.NewReader(msg.Body, p["boundary"])
	alt, err := related.NextPart()
	if err != nil {
		t.Fatal("missing alternatives")
	}
	kind, p, err = mime.ParseMediaType(alt.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/alternative" {
		t.Fatal("missing multipart/alternative")
	}
	parts := multipart.NewReader(alt, p["boundary"])
	for _, want := range []string{"text/plain", "text/html"} {
		part, err := parts.NextPart()
		if err != nil {
			t.Fatal("missing text alternative")
		}
		kind, _, err = mime.ParseMediaType(part.Header.Get("Content-Type"))
		if err != nil || kind != want {
			t.Fatal("wrong alternative order/type")
		}
		body, err := io.ReadAll(part) // NextPart transparently decodes quoted-printable.
		if err != nil {
			t.Fatal("cannot decode alternative")
		}
		if want == "text/plain" {
			if !strings.Contains(string(body), dummyCode) || strings.Contains(string(body), "<table") {
				t.Fatal("plain fallback invalid")
			}
		} else {
			for _, digit := range strings.Split(dummyCode, "") {
				if !strings.Contains(string(body), ">"+digit+"</td>") {
					t.Fatal("HTML missing digit")
				}
			}
			if !strings.Contains(string(body), "cid:facelink-logo") {
				t.Fatal("CID reference missing")
			}
		}
	}
	if _, err := parts.NextPart(); err != io.EOF {
		t.Fatal("unexpected alternative")
	}
	logo, err := related.NextPart()
	if err != nil || logo.Header.Get("Content-ID") != "<facelink-logo>" || logo.Header.Get("Content-Disposition") != "inline; filename=\"facelink-logo.png\"" {
		t.Fatal("invalid inline logo")
	}
	decoded, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, logo))
	if err != nil || !bytes.Equal(decoded, logoPNG) {
		t.Fatal("logo bytes changed")
	}
	if _, err := related.NextPart(); err != io.EOF {
		t.Fatal("unexpected related part")
	}
}

func TestOTPTemplateRendering(t *testing.T) {
	plain, html, err := renderOTP(dummyCode)
	if err != nil {
		t.Fatal("render failed")
	}
	for _, text := range []string{"Kode Verifikasi Anda", "Gunakan kode berikut untuk masuk ke akun FaceLink AI.", "Jangan bagikan kode ini kepada siapa pun.", "Jika Anda tidak meminta kode ini, abaikan email ini.", "Hanya kode terbaru yang berlaku."} {
		if !strings.Contains(plain, text) || !strings.Contains(html, text) {
			t.Fatal("required copy missing")
		}
	}
	if !strings.Contains(plain, "Kode berlaku selama 5 menit.") || !strings.Contains(html, "Kode berlaku selama <strong>5 menit.</strong>") {
		t.Fatal("expiry copy changed")
	}
	if strings.Count(html, "height=\"52\"") != 4 {
		t.Fatal("expected four boxes")
	}
	pos := -1
	for _, digit := range strings.Split(dummyCode, "") {
		next := strings.Index(html[pos+1:], ">"+digit+"</td>")
		if next < 0 {
			t.Fatal("digit order changed")
		}
		pos += next + 1
	}
	for _, forbidden := range []string{"<script", "<style", "https://", "http://", "<a ", "@font-face", "Shootmail"} {
		if strings.Contains(html, forbidden) {
			t.Fatal("unexpected external or active content")
		}
	}
}

func TestOTPTemplateRejectsInvalidPayloadAndEscapes(t *testing.T) {
	for _, code := range []string{"", "123", "12345", "12345678", "１２３４", "<script>", "12\r\n34", "123x"} {
		plain, html, err := renderOTP(code)
		if err == nil || plain != "" || html != "" {
			t.Fatal("invalid code rendered")
		}
	}
	var buf bytes.Buffer
	if err := otpTemplate.Execute(&buf, struct{ Digits []string }{[]string{"<img src=x onerror=bad>"}}); err != nil {
		t.Fatal("escape test failed")
	}
	if strings.Contains(buf.String(), "<img src=x") || !strings.Contains(buf.String(), "&lt;img") {
		t.Fatal("dynamic HTML not escaped")
	}
}

func TestOTPMessageMIME(t *testing.T) {
	s, err := New(Config{Host: "localhost", Port: 587, Username: "smtp-sender@example.test", AuthSecret: "dummy", From: "smtp-sender@example.test", ReplyTo: "support@example.test"})
	if err != nil {
		t.Fatal("sender config failed")
	}
	msg, err := s.message("recipient@example.test", dummyCode)
	if err != nil {
		t.Fatal("message build failed")
	}
	assertMessage(t, string(msg))
	for _, line := range strings.Split(string(msg), "\r\n") {
		if len(line) > 998 {
			t.Fatal("SMTP line exceeds limit")
		}
	}
	if _, err := s.message("recipient@example.test\r\nBcc: x@example.test", dummyCode); err == nil {
		t.Fatal("header injection allowed")
	}
}

// Opt-in local artifact generation. It cannot send mail and accepts no OTP input.
func TestWriteDummyPreview(t *testing.T) {
	dir := os.Getenv("FACELINK_EMAIL_PREVIEW_DIR")
	if dir == "" {
		t.Skip("local preview generation not requested")
	}
	plain, html, err := renderOTP(dummyCode)
	if err != nil {
		t.Fatal("preview render failed")
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal("preview directory failed")
	}
	for name, body := range map[string]string{"index.html": strings.ReplaceAll(html, "cid:facelink-logo", "facelink-logo.png"), "fallback.txt": plain} {
		if err = os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal("preview write failed")
		}
	}
	if err = os.WriteFile(filepath.Join(dir, "facelink-logo.png"), logoPNG, 0600); err != nil {
		t.Fatal("preview logo write failed")
	}
}

func TestQuotedPrintableRoundTrip(t *testing.T) {
	_, html, _ := renderOTP(dummyCode)
	var encoded bytes.Buffer
	w := quotedprintable.NewWriter(&encoded)
	_, _ = io.WriteString(w, html)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	decoded, err := io.ReadAll(quotedprintable.NewReader(&encoded))
	if err != nil || strings.ReplaceAll(string(decoded), "\r\n", "\n") != strings.ReplaceAll(html, "\r\n", "\n") {
		t.Fatal("HTML transfer encoding changed content")
	}
}
