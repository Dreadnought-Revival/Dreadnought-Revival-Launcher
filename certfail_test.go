package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestCertAdvice(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want []string
		not  string
	}{
		{"answered no", &certInstallError{addErr: syscall.Errno(errnoCancelled)}, []string{"answered No or closed", "0x4c7", "by hand"}, ""},
		{"refused", &certInstallError{addErr: syscall.Errno(5)}, []string{"Windows refused the certificate", "0x5", "Security software", "by hand"}, "choose Yes"},
		{"silently not trusted", &certInstallError{saved: true}, []string{"still does not trust it", "Install for this PC", "Local Machine"}, "Current User"},
		{"policy", &certInstallError{saved: true, userRootsOff: true}, []string{"policy on this PC", "Install for this PC"}, "by hand"},
		{"other", errors.New("open the Trusted Root store: example"), []string{"open the Trusted Root store: example", "by hand"}, ""},
	} {
		got := certAdvice(c.err, `X:\example.crt`)
		if offer := certOfferPC(c.err); offer != (c.name != "answered no") {
			t.Errorf("%s: offers the install for the whole PC: %v", c.name, offer)
		}
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q lacks %q", c.name, got, w)
			}
		}
		if c.not != "" && strings.Contains(got, c.not) {
			t.Errorf("%s: %q should not say %q", c.name, got, c.not)
		}
	}
}

func TestSaveCACopyAndLauncherLog(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if shown := saveCACopy([]byte("example der")); !strings.HasSuffix(shown, "dreadnought-server-ca.crt") {
		t.Fatalf("saveCACopy = %q", shown)
	}
	data, err := os.ReadFile(filepath.Join(launcherDataDir(), "dreadnought-server-ca.crt"))
	if err != nil || !strings.HasPrefix(string(data), "-----BEGIN CERTIFICATE-----") {
		t.Fatalf("copy: %q %v", data, err)
	}
	log := filepath.Join(launcherDataDir(), "launcher.log")
	launcherLog("first %d", 1)
	launcherLog("second")
	if data, _ = os.ReadFile(log); !strings.Contains(string(data), "first 1") || !strings.Contains(string(data), "second") {
		t.Fatalf("log: %q", data)
	}
	if err := os.WriteFile(log, make([]byte, launcherLogMax), 0o600); err != nil {
		t.Fatal(err)
	}
	launcherLog("fresh")
	if data, _ = os.ReadFile(log); len(data) > 100 {
		t.Fatalf("log not started over: %d bytes", len(data))
	}
}
