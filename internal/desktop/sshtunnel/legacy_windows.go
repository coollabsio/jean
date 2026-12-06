//go:build windows

package sshtunnel

import (
	"errors"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Rust app stored tokens with the keyring crate (2.3.3), whose Windows
// target name is "<account>.<service>" with a UTF-16 password blob. MyGo
// uses "<service>/<account>", so these read and remove the old entries.

var (
	advapi32        = windows.NewLazySystemDLL("advapi32.dll")
	procCredReadW   = advapi32.NewProc("CredReadW")
	procCredDeleteW = advapi32.NewProc("CredDeleteW")
	procCredFree    = advapi32.NewProc("CredFree")
)

const credTypeGeneric = 1

// credential is CREDENTIALW.
type credential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        windows.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

func legacyTarget(profileID string) (*uint16, error) {
	return windows.UTF16PtrFromString(account(profileID) + "." + keychainService)
}

func legacyKeyringGet(profileID string) (string, bool) {
	target, err := legacyTarget(profileID)
	if err != nil {
		return "", false
	}
	var cred *credential
	if r, _, _ := procCredReadW.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&cred))); r == 0 || cred == nil {
		return "", false
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(cred)))
	size := int(cred.CredentialBlobSize)
	if size == 0 || size%2 != 0 || cred.CredentialBlob == nil {
		return "", false
	}
	blob := unsafe.Slice(cred.CredentialBlob, size)
	units := make([]uint16, size/2)
	for i := range units {
		units[i] = uint16(blob[2*i]) | uint16(blob[2*i+1])<<8
	}
	return string(utf16.Decode(units)), true
}

func legacyKeyringDelete(profileID string) {
	target, err := legacyTarget(profileID)
	if err != nil {
		return
	}
	_, _, _ = procCredDeleteW.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0)
}

func isAddrInUse(err error) bool {
	return errors.Is(err, windows.WSAEADDRINUSE) || errors.Is(err, syscall.EADDRINUSE)
}
