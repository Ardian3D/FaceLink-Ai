package transporttrace

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// Wrap observes the raw stream just below the existing TLS server. It never
// changes I/O, decrypts data, sets deadlines, or retains record contents.
func Wrap(l net.Listener, peer string, output io.Writer) net.Listener {
	return &listener{Listener: l, peer: peer, output: output}
}

type listener struct {
	net.Listener
	peer   string
	output io.Writer
}

func peerPort(addr, peer string) (uint16, bool) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host != peer {
		return 0, false
	}
	value, err := strconv.ParseUint(port, 10, 16)
	return uint16(value), err == nil
}

func (l *listener) Accept() (net.Conn, error) {
	raw, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	port, ok := peerPort(raw.RemoteAddr().String(), l.peer)
	if !ok {
		return raw, nil
	}
	return &wireConn{
		Conn: raw,
		in:   decoder{port: port, dir: "rx", output: l.output},
		out:  decoder{port: port, dir: "tx", output: l.output},
	}, nil
}

type wireConn struct {
	net.Conn
	in, out decoder
}

func (c *wireConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.in.observe(p[:n])
	return n, err
}

func (c *wireConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.out.observe(p[:n])
	return n, err
}

type decoder struct {
	port   uint16
	dir    string
	output io.Writer

	header             [5]byte
	have               int
	recordType         byte
	remaining          int
	ciphered           bool
	handshakeHeader    [4]byte
	handshakeHave      int
	handshakeRemaining int
	alert              [2]byte
	alertHave          int
	events             int
	disabled           bool
}

func (d *decoder) emit(kind string, code, size int) {
	if d.events >= 64 {
		return
	}
	d.events++
	fmt.Fprintf(d.output, "tls_wire port=%d dir=%s kind=%s code=%d bytes=%d utc_ms=%d\n",
		d.port, d.dir, kind, code, size, time.Now().UnixMilli())
}

func (d *decoder) observe(input []byte) {
	for len(input) != 0 && d.events < 64 && !d.disabled {
		if d.remaining == 0 {
			n := copy(d.header[d.have:], input)
			d.have += n
			input = input[n:]
			if d.have != len(d.header) {
				return
			}
			d.have = 0
			d.recordType = d.header[0]
			d.remaining = int(binary.BigEndian.Uint16(d.header[3:]))
			if d.recordType < 20 || d.recordType > 24 || d.header[1] != 3 || d.remaining > 18432 {
				d.emit("unparsed", 0, 0)
				d.disabled = true
				return
			}
			d.emit("record", int(d.recordType), d.remaining)
			if d.recordType == 20 {
				d.ciphered = true
			}
			d.alertHave = 0
			if d.remaining == 0 {
				continue
			}
		}
		n := min(len(input), d.remaining)
		if !d.ciphered {
			switch d.recordType {
			case 22:
				d.handshakes(input[:n])
			case 21:
				used := copy(d.alert[d.alertHave:], input[:n])
				d.alertHave += used
				if used > 0 && d.alertHave == len(d.alert) {
					d.emit("clear_alert", int(d.alert[1]), int(d.alert[0]))
				}
			}
		}
		input = input[n:]
		d.remaining -= n
	}
}

func (d *decoder) handshakes(input []byte) {
	for len(input) != 0 && d.events < 64 {
		if d.handshakeRemaining == 0 {
			n := copy(d.handshakeHeader[d.handshakeHave:], input)
			d.handshakeHave += n
			input = input[n:]
			if d.handshakeHave != len(d.handshakeHeader) {
				return
			}
			d.handshakeHave = 0
			h := d.handshakeHeader
			d.handshakeRemaining = int(h[1])<<16 | int(h[2])<<8 | int(h[3])
			d.emit("handshake", int(h[0]), d.handshakeRemaining)
		}
		n := min(len(input), d.handshakeRemaining)
		d.handshakeRemaining -= n
		input = input[n:]
	}
}

// Errors extracts only an allowlisted category and the approved peer's ephemeral port.
// The original message, including TLS input or addresses, is never printed.
type Errors struct {
	Peer   string
	Output io.Writer
}

func (s Errors) Write(p []byte) (int, error) {
	line := string(p)
	_, after, ok := strings.Cut(line, "TLS handshake error from ")
	if !ok {
		return len(p), nil
	}
	addr, text, ok := strings.Cut(after, ": ")
	if !ok {
		return len(p), nil
	}
	port, ok := peerPort(addr, s.Peer)
	if !ok {
		return len(p), nil
	}
	lower := strings.ToLower(text)
	class := "other"
	switch {
	case strings.Contains(lower, "i/o timeout") || strings.Contains(lower, "deadline exceeded"):
		class = "timeout"
	case strings.Contains(lower, "reset"):
		class = "peer_reset"
	case strings.Contains(lower, "remote error: tls:"):
		class = "peer_tls_alert"
	case strings.Contains(lower, "eof"):
		class = "peer_eof"
	case strings.Contains(lower, "bad certificate") || strings.Contains(lower, "x509"):
		class = "certificate"
	case strings.Contains(lower, "first record does not look"):
		class = "invalid_first_record"
	case strings.Contains(lower, "version") || strings.Contains(lower, "cipher suite"):
		class = "protocol_or_cipher"
	}
	fmt.Fprintf(s.Output, "tls_error port=%d class=%s utc_ms=%d\n", port, class, time.Now().UnixMilli())
	return len(p), nil
}
