//go:build !windows

package pilotmode

func replaceCheckpoint(string, string) error { return ErrDisabled }
