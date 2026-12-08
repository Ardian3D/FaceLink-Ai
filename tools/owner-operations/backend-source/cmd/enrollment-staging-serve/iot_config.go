package main

import "net"

// No wildcard/public/hostname bind, no HTTP exception. Not an instruction to
// open a listener now; LAN use requires a separately approved hardware session.
func iotListenAllowed(addr string, enabled, explicit, insecure bool) bool {
	if explicit && (!enabled || insecure) {
		return false
	}
	if loopback(addr) {
		return true
	}
	if !enabled || !explicit || insecure {
		return false
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.To4() != nil && ip.IsPrivate()
}

// A concrete LAN bind alone cannot serve an APK using loopback ADB reverse.
// The optional second origin shares the same HTTPS handler/state, never a proxy.
func iotLoopbackAllowed(primary, extra string, enabled, explicit, insecure bool) bool {
	if extra == "" {
		return true
	}
	return enabled && explicit && !insecure && !loopback(primary) &&
		iotListenAllowed(primary, enabled, explicit, insecure) && loopback(extra)
}
