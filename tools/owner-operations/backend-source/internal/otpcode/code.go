// Package otpcode defines the single email OTP format for every environment.
package otpcode

import (
	"crypto/rand"
	"fmt"
	"io"
	"math/big"
)

const Digits = 4

func Valid(code string) bool {
	if len(code) != Digits {
		return false
	}
	for i := range code {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

func Generate() (string, error) { return generate(rand.Reader) }

func generate(source io.Reader) (string, error) {
	// rand.Int uses rejection sampling, not biased modulo reduction.
	n, err := rand.Int(source, big.NewInt(10000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%04d", n.Int64()), nil
}
