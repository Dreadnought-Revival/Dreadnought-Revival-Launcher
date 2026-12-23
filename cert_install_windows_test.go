package main

// Neither test can bring up Windows' certificate question: what they offer the
// store is not a certificate, and Play refuses before anything is added.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setPendingCA(t *testing.T, der []byte) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	old, oldSource := pendingCA, pendingCASource
	pendingCA, pendingCASource = der, caSourceList
	t.Cleanup(func() { pendingCA, pendingCASource = old, oldSource })
}

func launcherLogText(t *testing.T) string {
	data, err := os.ReadFile(filepath.Join(os.Getenv("LOCALAPPDATA"), "DreadnoughtPrivateServer", "launcher.log"))
	if err != nil {
		t.Fatalf("no launcher.log: %v", err)
	}
	return string(data)
}

func TestInstallCertReportsWindowsError(t *testing.T) {
	setPendingCA(t, []byte("not a certificate"))
	r := (&launcherAPI{}).InstallCert()
	if r["ok"] != false {
		t.Fatalf("InstallCert = %v", r)
	}
	msg, _ := r["error"].(string)
	if !strings.Contains(msg, "error 0x") || !strings.Contains(msg, "dreadnought-server-ca.crt") {
		t.Errorf("message without Windows' error or the file to add by hand: %q", msg)
	}
	if log := launcherLogText(t); !strings.Contains(log, "Certificate not installed") || !strings.Contains(log, "Windows error") {
		t.Errorf("log: %q", log)
	}
}

func TestPlayOffersTheCertificateAgain(t *testing.T) {
	// A made-up CA that is in no store.
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Example Test CA"},
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	setPendingCA(t, der)
	r := (&launcherAPI{}).Play()
	info, _ := r["certInfo"].(map[string]any)
	if r["cert"] != true || info["name"] != "Example Test CA" || info["fingerprint"] == "" {
		t.Errorf("Play = %v", r)
	}
	if log := launcherLogText(t); !strings.Contains(log, "Play refused") {
		t.Errorf("log: %q", log)
	}
}
