//go:build !windows

package smtpdpapi

func unprotect([]byte) ([]byte, error) { return nil, errRef }
