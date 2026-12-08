//go:build windows

package scanapproval

import (
	"golang.org/x/sys/windows"
	"unsafe"
)

func OwnerOnly(path string) error {
	name, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return ErrDenied
	}
	attr, e := windows.GetFileAttributes(name)
	if e != nil || attr&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return ErrDenied
	}
	token, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil {
		return ErrDenied
	}
	sd, e := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if e != nil {
		return ErrDenied
	}
	owner, _, e := sd.Owner()
	if e != nil || !owner.Equals(token.User.Sid) {
		return ErrDenied
	}
	control, _, e := sd.Control()
	if e != nil || control&windows.SE_DACL_PROTECTED == 0 {
		return ErrDenied
	}
	acl, _, e := sd.DACL()
	if e != nil || acl == nil || acl.AceCount != 1 {
		return ErrDenied
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if e = windows.GetAce(acl, 0, &ace); e != nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
		return ErrDenied
	}
	sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	if !sid.Equals(token.User.Sid) {
		return ErrDenied
	}
	return nil
}
