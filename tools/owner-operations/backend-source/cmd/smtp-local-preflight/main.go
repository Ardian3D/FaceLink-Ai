package main

import (
	"flag"
	"fmt"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/smtpdpapi"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/smtpemail"
	"os"
)

func main() {
	f := flag.Bool("offline-check", false, "local DPAPI and config constructor only; NEVER sends SMTP")
	p := flag.String("reference", "", "private reference path")
	flag.Parse()
	if !*f {
		fmt.Println(`{"state":"OFF","smtp_network_requests":0}`)
		return
	}
	c, e := smtpdpapi.ReadReference(*p)
	if e == nil {
		_, e = smtpemail.New(c)
	}
	c.AuthSecret = ""
	if e != nil {
		fmt.Fprintln(os.Stderr, "SMTP_LOCAL_PREFLIGHT_REFUSED; no credential values emitted")
		os.Exit(1)
	}
	fmt.Println(`{"state":"SMTP_DPAPI_CONFIG_PASS","smtp_network_requests":0,"emails_sent":0,"secret_persisted_as_plaintext":false}`)
}
