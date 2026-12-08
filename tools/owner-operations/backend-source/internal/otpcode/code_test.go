package otpcode

import (
	"bytes"
	"testing"
)

func TestFourDigitsAndBoundaries(t *testing.T) {
	for _, tc := range []struct {
		raw  []byte
		want string
	}{
		{[]byte{0, 0}, "0000"}, {[]byte{0, 1}, "0001"}, {[]byte{0x27, 0x0f}, "9999"},
		// Rejection sampling: 10000 is rejected before accepting 1.
		{[]byte{0x27, 0x10, 0, 1}, "0001"},
	} {
		got, err := generate(bytes.NewReader(tc.raw))
		if err != nil || got != tc.want || !Valid(got) {
			t.Fatal("format/boundary failure")
		}
	}
	for range 1000 {
		got, err := Generate()
		if err != nil || !Valid(got) {
			t.Fatal("secure generator failed")
		}
	}
	if _, err := generate(bytes.NewReader(nil)); err == nil {
		t.Fatal("entropy failure ignored")
	}
	for _, bad := range []string{"123", "12345", "12345678", "１２３４", "١٢٣٤", "12a4", " 123", "123\n"} {
		if Valid(bad) {
			t.Fatal("invalid format allowed")
		}
	}
}
