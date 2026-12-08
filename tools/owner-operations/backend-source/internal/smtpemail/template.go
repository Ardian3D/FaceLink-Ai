package smtpemail

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/otpcode"
	"html/template"
	"io"
	"mime/multipart"
	"mime/quotedprintable"
	"net/textproto"
	"strings"
)

// Local assets only: no external image request, telemetry or font download.
//
//go:embed otp.html
var otpHTML string

//go:embed assets/logo-mark.png
var logoPNG []byte

var otpTemplate = template.Must(template.New("otp").Parse(otpHTML))

func validCode(code string) bool {
	return otpcode.Valid(code)
}

func renderOTP(code string) (string, string, error) {
	if !validCode(code) {
		return "", "", errors.New("smtp: payload tidak sah")
	}
	var html bytes.Buffer
	// html/template escapes all dynamic content; never cast OTP to template.HTML.
	if err := otpTemplate.Execute(&html, struct{ Digits []string }{strings.Split(code, "")}); err != nil {
		return "", "", errors.New("smtp: template gagal")
	}
	plain := "FaceLink AI\r\n\r\nKode Verifikasi Anda\r\nGunakan kode berikut untuk masuk ke akun FaceLink AI.\r\n\r\n" + code + "\r\n\r\nKode berlaku selama 5 menit.\r\nHanya kode terbaru yang berlaku.\r\nJangan bagikan kode ini kepada siapa pun.\r\n\r\nJika Anda tidak meminta kode ini, abaikan email ini.\r\n"
	return plain, html.String(), nil
}

// message contains multipart/alternative inside multipart/related for the CID
// logo. Text clients receive plain text; HTML clients can display the local logo.
func (s *Sender) message(to, code string) ([]byte, error) {
	if !validAddress(to) {
		return nil, errors.New("smtp: payload tidak sah")
	}
	plain, html, err := renderOTP(code)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	related := multipart.NewWriter(&buf)
	fmt.Fprintf(&buf, "From: %s\r\nTo: %s\r\nSubject: Kode masuk FaceLink AI\r\nMIME-Version: 1.0\r\n", s.cfg.From, to)
	if s.cfg.ReplyTo != "" {
		fmt.Fprintf(&buf, "Reply-To: %s\r\n", s.cfg.ReplyTo)
	}
	fmt.Fprintf(&buf, "Content-Type: multipart/related; type=\"multipart/alternative\"; boundary=\"%s\"\r\n\r\n", related.Boundary())
	var alternative bytes.Buffer
	alt := multipart.NewWriter(&alternative)
	for _, part := range []struct{ kind, body string }{{"text/plain", plain}, {"text/html", html}} {
		w, err := alt.CreatePart(textproto.MIMEHeader{"Content-Type": {part.kind + "; charset=UTF-8"}, "Content-Transfer-Encoding": {"quoted-printable"}})
		if err != nil {
			return nil, err
		}
		qp := quotedprintable.NewWriter(w)
		if _, err = io.WriteString(qp, part.body); err != nil {
			return nil, err
		}
		if err = qp.Close(); err != nil {
			return nil, err
		}
	}
	if err = alt.Close(); err != nil {
		return nil, err
	}
	w, err := related.CreatePart(textproto.MIMEHeader{"Content-Type": {"multipart/alternative; boundary=\"" + alt.Boundary() + "\""}})
	if err != nil {
		return nil, err
	}
	if _, err = w.Write(alternative.Bytes()); err != nil {
		return nil, err
	}
	w, err = related.CreatePart(textproto.MIMEHeader{"Content-Type": {"image/png"}, "Content-ID": {"<facelink-logo>"}, "Content-Disposition": {"inline; filename=\"facelink-logo.png\""}, "Content-Transfer-Encoding": {"base64"}})
	if err != nil {
		return nil, err
	}
	encoded := base64.StdEncoding.EncodeToString(logoPNG)
	for len(encoded) > 0 {
		n := min(76, len(encoded))
		if _, err = io.WriteString(w, encoded[:n]+"\r\n"); err != nil {
			return nil, err
		}
		encoded = encoded[n:]
	}
	if err = related.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
