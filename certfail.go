package main

// What the launcher says and records when a certificate could not be
// installed. No build tag, so the texts are tested on every platform.

import (
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Windows' "The operation was canceled by the user", plain and as HRESULT:
// what the certificate question answered No (or closed) gives.
const (
	errnoCancelled        = 1223
	errnoCancelledHRESULT = 0x800704C7
)

// certInstallError is a certificate that is not trusted after installing it.
type certInstallError struct {
	addErr error // Windows' error from adding it; nil when it reported success
	saved  bool  // it is in the user's own registry store all the same
	// userRootsOff: a policy stops Windows trusting certificates a user adds.
	userRootsOff bool
}

func (e *certInstallError) Error() string {
	what := "Windows reported success, but the certificate is not in the Trusted Root store"
	if e.addErr != nil {
		what = "adding the certificate failed: " + e.addErr.Error()
		var errno syscall.Errno
		if errors.As(e.addErr, &errno) {
			what += fmt.Sprintf(" (Windows error %#x)", uintptr(errno))
		}
	}
	return fmt.Sprintf("%s [saved for this user: %v, user certificates disabled by policy: %v]", what, e.saved, e.userRootsOff)
}

func (e *certInstallError) Unwrap() error { return e.addErr }

// certAdvice is the player's text for a failed install: what Windows said and
// what to do. file is a copy of the certificate to add by hand ("" = none).
func certAdvice(err error, file string) string {
	var fail *certInstallError
	var errno syscall.Errno
	msg := "The certificate was not installed: " + err.Error() + "."
	if errors.As(err, &fail) {
		switch {
		case fail.userRootsOff:
			// Adding it by hand for this user would not help either.
			return "A policy on this PC stops Windows from trusting certificates you add, so the game " +
				"cannot connect. On a work or school PC ask its administrator; otherwise check " +
				"security or \"hardening\" tools. Please report this with launcher.log."
		case fail.addErr == nil:
			msg = "Windows accepted the certificate but still does not trust it. Security software or a " +
				"Windows policy is probably blocking it: allow it there, then try again."
		case errors.As(fail.addErr, &errno) && (errno == errnoCancelled || uintptr(errno) == errnoCancelledHRESULT):
			msg = fmt.Sprintf("Windows did not add the certificate (error %#x): its question was answered No "+
				"or closed. Try again and choose Yes.", uintptr(errno))
		case errors.As(fail.addErr, &errno):
			msg = fmt.Sprintf("Windows refused the certificate: %s (error %#x). Security software or a "+
				"Windows policy may be blocking it: allow it there, then try again.", errno.Error(), uintptr(errno))
		}
	}
	if file != "" {
		msg += " To add it by hand: open " + file + " > Install Certificate > Current User > " +
			"Place all certificates in the following store > Trusted Root Certification Authorities."
	}
	return msg
}

// launcherDataDir is the launcher's folder under LOCALAPPDATA.
func launcherDataDir() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "DreadnoughtPrivateServer")
}

// saveCACopy writes the PUBLIC certificate where the player can open it, and
// returns that path as the message shows it ("" when it could not be written).
func saveCACopy(der []byte) string {
	const name = "dreadnought-server-ca.crt"
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if os.MkdirAll(launcherDataDir(), 0o700) != nil ||
		os.WriteFile(filepath.Join(launcherDataDir(), name), data, 0o600) != nil {
		return ""
	}
	return `%LOCALAPPDATA%\DreadnoughtPrivateServer\` + name
}

// launcherLogMax: the log starts over once it is this large.
const launcherLogMax = 256 << 10

// launcherLog prints a line and keeps it in launcher.log: the desktop window
// has no console, so what is only printed is lost.
func launcherLog(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	fmt.Println(line)
	if os.MkdirAll(launcherDataDir(), 0o700) != nil {
		return
	}
	path := filepath.Join(launcherDataDir(), "launcher.log")
	mode := os.O_APPEND
	if info, err := os.Stat(path); err == nil && info.Size() >= launcherLogMax {
		mode = os.O_TRUNC
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|mode, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), line)
}
