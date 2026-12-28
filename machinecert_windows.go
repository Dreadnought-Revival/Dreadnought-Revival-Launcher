//go:build windows

package main

// The second way to install the server's certificate: for the whole PC.
//
// On some PCs Windows takes a certificate for the current user, reports
// success, and does not trust it (reports of 2026-12-23 and 2026-12-27; why is
// not known, and it cannot be reproduced under Wine). Adding it to the Local
// Machine store by hand helped the first of them. A user's view of Trusted
// Root includes that store, so caTrusted finds it there. It needs
// administrator rights, so Windows' own certutil does it behind the usual
// question; the launcher itself never runs as administrator. Only offered
// after the normal install failed (InstallCert).

import (
	"crypto/sha1" //nolint:gosec // the thumbprint certutil names a certificate by, not a check
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// openMachineRootStore is the PC's Trusted Root store, for reading.
func openMachineRootStore() (windows.Handle, error) {
	name, _ := windows.UTF16PtrFromString("ROOT")
	store, err := windows.CertOpenStore(windows.CERT_STORE_PROV_SYSTEM, 0, 0,
		windows.CERT_SYSTEM_STORE_LOCAL_MACHINE|windows.CERT_STORE_READONLY_FLAG, uintptr(unsafe.Pointer(name)))
	if err != nil {
		return 0, fmt.Errorf("open this PC's Trusted Root store: %w", err)
	}
	return store, nil
}

// machineThumbprint is the SHA-1 thumbprint of the certificate with this
// SHA-256 hash in the PC's Trusted Root store, "" when it is not there.
func machineThumbprint(hash string) string {
	store, err := openMachineRootStore()
	if err != nil {
		return ""
	}
	defer func() { _ = windows.CertCloseStore(store, 0) }()
	var ctx *windows.CertContext
	for {
		ctx, err = windows.CertEnumCertificatesInStore(store, ctx)
		if err != nil || ctx == nil {
			return ""
		}
		if der := unsafe.Slice(ctx.EncodedCert, ctx.Length); certHash(der) == hash {
			sum := sha1.Sum(der) //nolint:gosec // see the import
			_ = windows.CertFreeCertificateContext(ctx)
			return hex.EncodeToString(sum[:])
		}
	}
}

// installCAForPC adds the CA to the PC's Trusted Root store and checks that
// this user trusts it afterwards.
func installCAForPC(der []byte) error {
	launcherLog("[*] Launcher %s: installing the server's certificate for this PC; Windows will ask for administrator rights.", launcherVersion)
	err := errors.New("the certificate file could not be written")
	if saveCACopy(der) != "" {
		err = certutilAsAdmin(`-f -addstore Root "` + filepath.Join(launcherDataDir(), caCopyName) + `"`)
	}
	if caVisible(der) {
		launcherLog("[+] Server certificate installed for this PC.")
		return nil
	}
	if err == nil {
		err = errors.New("Windows still does not trust it")
	}
	launcherLog("[!] Certificate not installed for this PC: %v", err)
	return err
}

// removeCAFromPC removes the certificate with this hash from the PC's store.
func removeCAFromPC(thumbprint string) error {
	return certutilAsAdmin("-delstore Root " + thumbprint)
}

// shellExecuteInfo is SHELLEXECUTEINFOW.
type shellExecuteInfo struct {
	size       uint32
	mask       uint32
	hwnd       uintptr
	verb       *uint16
	file       *uint16
	parameters *uint16
	directory  *uint16
	show       int32
	instApp    uintptr
	idList     uintptr
	class      *uint16
	keyClass   uintptr
	hotKey     uint32
	icon       uintptr
	process    windows.Handle
}

const (
	seeMaskNoCloseProcess = 0x00000040
	seeMaskNoAsync        = 0x00000100
	seeMaskFlagNoUI       = 0x00000400
)

// certutilAsAdmin runs Windows' certutil with administrator rights and waits
// for it. The player's No is errnoCancelled. Replaced by tests.
var certutilAsAdmin = func(args string) error {
	system, err := windows.GetSystemDirectory() // the full path, never a certutil.exe found elsewhere
	if err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, err := windows.UTF16PtrFromString(filepath.Join(system, "certutil.exe"))
	if err != nil {
		return err
	}
	params, err := windows.UTF16PtrFromString(args)
	if err != nil {
		return err
	}
	info := shellExecuteInfo{mask: seeMaskNoCloseProcess | seeMaskNoAsync | seeMaskFlagNoUI,
		verb: verb, file: file, parameters: params, show: windows.SW_HIDE}
	info.size = uint32(unsafe.Sizeof(info))
	if r, _, callErr := shell32.NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info))); r == 0 {
		return callErr
	}
	if info.process == 0 {
		return errors.New("certutil did not start")
	}
	defer func() { _ = windows.CloseHandle(info.process) }()
	if ev, err := windows.WaitForSingleObject(info.process, 60_000); err != nil || ev != windows.WAIT_OBJECT_0 {
		return errors.New("certutil did not finish")
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.process, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("certutil failed: %w", syscall.Errno(code))
	}
	return nil
}

// InstallCertForPC is the second button of the certificate screen.
func (a *launcherAPI) InstallCertForPC() map[string]any {
	ca := currentCA()
	if ca == nil || caVisible(ca) {
		return map[string]any{"ok": true}
	}
	if err := installCAForPC(ca); err != nil {
		return map[string]any{"ok": false, "forPC": true, "error": certForPCAdvice(err)}
	}
	noteCertUsed(ca, currentServerName)
	return map[string]any{"ok": true}
}
