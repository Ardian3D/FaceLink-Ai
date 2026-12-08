// Offline validation only: no listener, trust-store mutation or CA private key.
package main

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"os"
	"time"
)

func main() {
	cert := flag.String("cert", "", "new server leaf path")
	key := flag.String("server-key", "", "new server key path, never CA key")
	ca := flag.String("public-ca", "", "public CA only")
	host := flag.String("host", "192.168.1.5", "approved LAN IPv4")
	flag.Parse()
	if *cert == "" || *key == "" || *ca == "" {
		fmt.Println(`{"state":"OFF","side_effects":false}`)
		return
	}
	if run(*cert, *key, *ca, *host) != nil {
		fmt.Fprintln(os.Stderr, "FINAL_TLS_PREFLIGHT_REFUSED; no private material emitted")
		os.Exit(1)
	}
}
func run(cert, key, ca, host string) error {
	pair, e := tls.LoadX509KeyPair(cert, key)
	if e != nil {
		return e
	}
	leaf, e := x509.ParseCertificate(pair.Certificate[0])
	if e != nil {
		return e
	}
	b, e := os.ReadFile(ca)
	if e != nil {
		return e
	}
	block, _ := pem.Decode(b)
	if block == nil || block.Type != "CERTIFICATE" {
		return os.ErrInvalid
	}
	root, e := x509.ParseCertificate(block.Bytes)
	if e != nil || !root.IsCA {
		return os.ErrInvalid
	}
	if root.NotAfter.Before(time.Now().AddDate(5, 0, 0)) || leaf.NotAfter.Before(time.Now().AddDate(0, 6, 0)) {
		return os.ErrInvalid
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(b) {
		return os.ErrInvalid
	}
	for _, h := range []string{host, "127.0.0.1", "localhost"} {
		if _, e = leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: h, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); e != nil {
			return e
		}
	}
	r := sha256.Sum256(root.Raw)
	l := sha256.Sum256(leaf.Raw)
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"state": "PASS_OFFLINE_GO_TLS", "CA_SHA256": hex.EncodeToString(r[:]), "leaf_SHA256": hex.EncodeToString(l[:]), "CA_not_after_UTC": root.NotAfter.UTC(), "leaf_not_after_UTC": leaf.NotAfter.UTC(), "SAN_verified": []string{host, "127.0.0.1", "localhost"}, "server_key_matches_leaf": true, "CA_signing_key_read": false, "network_listener": false, "system_trust_changed": false})
}
