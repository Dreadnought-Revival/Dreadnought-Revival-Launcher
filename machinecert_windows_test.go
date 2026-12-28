//go:build windows

package main

// certutil is replaced: the real one brings up Windows' administrator question.

import (
	"errors"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func fakeCertutil(t *testing.T, run func(args string) error) {
	old, oldVisible, oldSaved, oldAdd := certutilAsAdmin, caVisible, savedForUser, addToStore
	certutilAsAdmin = run
	t.Cleanup(func() { certutilAsAdmin, caVisible, savedForUser, addToStore = old, oldVisible, oldSaved, oldAdd })
}

// What players reported: Windows says it added the certificate, and does not
// trust it. The window then offers the PC's store, and that gets them in.
func TestSilentRefusalOffersThePCStore(t *testing.T) {
	_, _, der := testCA(t)
	setPendingCA(t, der)
	trusted, ran := false, ""
	fakeCertutil(t, func(args string) error { ran, trusted = args, true; return nil })
	caVisible = func([]byte) bool { return trusted }
	addToStore = func(_ windows.Handle, _ []byte) error { return nil }

	r := (&launcherAPI{}).InstallCert()
	if r["ok"] != false || r["forPC"] != true || ran != "" {
		t.Fatalf("InstallCert = %v, ran %q", r, ran)
	}
	if r = (&launcherAPI{}).InstallCertForPC(); r["ok"] != true {
		t.Fatalf("InstallCertForPC = %v", r)
	}
	if !strings.HasPrefix(ran, `-f -addstore Root "`) || !strings.HasSuffix(ran, `dreadnought-server-ca.crt"`) {
		t.Errorf("certutil %s", ran)
	}
}

func TestPCStoreFailuresAreExplained(t *testing.T) {
	_, _, der := testCA(t)
	setPendingCA(t, der)
	var answer error
	fakeCertutil(t, func(string) error { return answer })
	for _, c := range []struct {
		answer error
		want   string
	}{
		{syscall.Errno(errnoCancelled), "choose Yes"},
		{errors.New("certutil did not finish"), "certutil did not finish"},
		{nil, "still does not trust it"},
	} {
		answer = c.answer
		r := (&launcherAPI{}).InstallCertForPC()
		if msg, _ := r["error"].(string); r["ok"] != false || !strings.Contains(msg, c.want) {
			t.Errorf("%v: %v", c.answer, r)
		}
	}
	if log := launcherLogText(t); !strings.Contains(log, "not installed for this PC") {
		t.Errorf("log: %q", log)
	}
}

// A certificate that is not in the PC's store never asks for administrator
// rights when it is removed.
func TestRemovingAUserCertificateNeedsNoAdministrator(t *testing.T) {
	_, _, der := testCA(t)
	fakeCertutil(t, func(args string) error { t.Errorf("certutil %s", args); return nil })
	if removed, err := removeCertFromStore(certHash(der)); removed || err != nil {
		t.Errorf("removed %v, %v", removed, err)
	}
}
