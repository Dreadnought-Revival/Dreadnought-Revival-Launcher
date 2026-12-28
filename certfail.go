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
			return "A policy on this PC stops Windows from trusting certificates you add for yourself. " +
				"Use \"Install for this PC\": Windows asks for administrator rights. On a work or " +
				"school PC ask its administrator."
		case fail.addErr == nil:
			// Current User is the store that just failed: by hand it is Local Machine.
			msg = "Windows accepted the certificate but still does not trust it. " +
				"Use \"Install for this PC\": Windows asks for administrator rights."
			if file != "" {
				msg += certByHand(file, "Local Machine")
			}
			return msg
		case cancelled(fail.addErr) && errors.As(fail.addErr, &errno):
			msg = fmt.Sprintf("Windows did not add the certificate (error %#x): its question was answered No "+
				"or closed. Try again and choose Yes.", uintptr(errno))
		case errors.As(fail.addErr, &errno):
			msg = fmt.Sprintf("Windows refused the certificate: %s (error %#x). Security software or a "+
				"Windows policy may be blocking it: allow it there, then try again.", errno.Error(), uintptr(errno))
		}
	}
	if file != "" {
		msg += certByHand(file, "Current User")
	}
	return msg
}

func certByHand(file, store string) string {
	return " To add it by hand: open " + file + " > Install Certificate > " + store + " > " +
		"Place all certificates in the following store > Trusted Root Certification Authorities."
}

// certOfferPC: whether a failed install is one that adding the certificate for
// the whole PC may get past. Not after a No: that one only needs a Yes.
func certOfferPC(err error) bool { return !cancelled(err) }

func cancelled(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == errnoCancelled || uintptr(errno) == errnoCancelledHRESULT)
}

// certForPCAdvice is the player's text when that failed too.
func certForPCAdvice(err error) string {
	if cancelled(err) {
		return "The certificate was not installed: the question for administrator rights was answered No. " +
			"Try again and choose Yes."
	}
	return "The certificate was not installed for this PC either: " + err.Error() + ". Security software may be " +
		"blocking it. Please report this with launcher.log (in %LOCALAPPDATA%\\DreadnoughtPrivateServer)."
}

// launcherDataDir is the launcher's folder under LOCALAPPDATA.
func launcherDataDir() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "DreadnoughtPrivateServer")
}

// caCopyName is the certificate's copy in launcherDataDir.
const caCopyName = "dreadnought-server-ca.crt"

// saveCACopy writes the PUBLIC certificate where the player can open it, and
// returns that path as the message shows it ("" when it could not be written).
func saveCACopy(der []byte) string {
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if os.MkdirAll(launcherDataDir(), 0o700) != nil ||
		os.WriteFile(filepath.Join(launcherDataDir(), caCopyName), data, 0o600) != nil {
		return ""
	}
	return `%LOCALAPPDATA%\DreadnoughtPrivateServer\` + caCopyName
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
