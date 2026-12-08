//go:build windows

package enrollmentsecure

import (
	"bytes"
	"golang.org/x/sys/windows"
	"os"
	"runtime"
	"testing"
)

func TestPilotDPAPIWrongSecurityContextDenied(t *testing.T) {
	// No account creation or existing credential access. Fresh dummy material is
	// decrypted on a locked thread impersonating Windows' anonymous identity.
	wrapped, err := protectKey(bytes.Repeat([]byte{31}, 32), "template:1")
	if err != nil {
		t.Fatal(err)
	}
	defer clear(wrapped)
	adv := windows.NewLazySystemDLL("advapi32.dll")
	imp := adv.NewProc("ImpersonateAnonymousToken")
	rev := adv.NewProc("RevertToSelf")
	if imp.Find() != nil || rev.Find() != nil {
		t.Skip("anonymous impersonation unavailable")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ok, _, _ := imp.Call(^uintptr(1))
	if ok == 0 {
		t.Skip("anonymous context not permitted; named second-user test remains NOT_RUN")
	}
	plain, openErr := unprotectKey(wrapped, "template:1")
	clear(plain)
	reverted, _, _ := rev.Call()
	if reverted == 0 {
		os.Exit(4)
	}
	if openErr == nil {
		t.Fatal("DPAPI accepted anonymous security context")
	}
}
