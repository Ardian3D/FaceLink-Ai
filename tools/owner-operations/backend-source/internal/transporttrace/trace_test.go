package transporttrace

import (
	"bytes"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func rec(kind byte, body []byte) []byte {
	return append([]byte{kind, 3, 3, byte(len(body) >> 8), byte(len(body))}, body...)
}

func TestMetadataOnlyTLS12Records(t *testing.T) {
	var out bytes.Buffer
	d := decoder{port: 44991, dir: "rx", output: &out}
	input := bytes.Join([][]byte{
		rec(22, []byte{1, 0, 0, 14, 's', 'e', 'c', 'r', 'e', 't', '-'}),
		rec(22, []byte{'p', 'a', 'y', 'l', 'o', 'a', 'd', 11, 0, 0, 0}),
		rec(21, []byte{2, 42}),
		rec(20, []byte{1}),
		rec(22, []byte{2, 0, 0, 0}),
		rec(23, []byte("IMAGE_OR_TOKEN_MUST_NEVER_PRINT")),
	}, nil)
	for _, b := range input {
		d.observe([]byte{b})
	}
	s := out.String()
	for _, want := range []string{"kind=handshake code=1 bytes=14", "kind=handshake code=11 bytes=0",
		"kind=clear_alert code=42 bytes=2", "kind=record code=23"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q", want)
		}
	}
	for _, forbidden := range []string{"secret", "IMAGE_OR_TOKEN", "kind=handshake code=2 "} {
		if strings.Contains(s, forbidden) {
			t.Fatalf("leaked or misclassified %q", forbidden)
		}
	}
}

func TestHandshakeErrorLogsAreSanitized(t *testing.T) {
	var out bytes.Buffer
	e := Errors{Peer: "192.168.1.12", Output: &out}
	for _, text := range []string{
		"prefix TLS handshake error from 192.168.1.12:40002: read tcp x: i/o timeout SECRET",
		"prefix TLS handshake error from 192.168.1.12:40003: remote error: tls: bad certificate SECRET",
		"prefix TLS handshake error from 192.168.1.13:40004: SECRET",
		"unrelated SECRET",
	} {
		if n, err := fmt.Fprint(e, text); err != nil || n != len(text) {
			t.Fatal(n, err)
		}
	}
	s := out.String()
	if strings.Count(s, "\n") != 2 || !strings.Contains(s, "port=40002 class=timeout") ||
		!strings.Contains(s, "port=40003 class=peer_tls_alert") || strings.Contains(s, "SECRET") {
		t.Fatal(s)
	}
}

func TestListenerDoesNotModifyTCP(t *testing.T) {
	underlying, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer underlying.Close()
	var out bytes.Buffer
	l := Wrap(underlying, "127.0.0.1", &out)
	raw, err := net.DialTimeout("tcp4", l.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	server, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	packet := rec(22, []byte{2, 0, 0, 1, 111})
	if _, err = raw.Write(packet); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(packet))
	if n, err := server.Read(buf); err != nil || n != len(packet) || !bytes.Equal(buf, packet) {
		t.Fatalf("I/O changed")
	}
	if !strings.Contains(out.String(), "kind=handshake code=2 bytes=1") {
		t.Fatal(out.String())
	}
}
