//go:build windows

package main

import (
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/Dreadnought-Revival/Dreadnought-Revival-Launcher/offline"
)

// signedIn is a launcher with a player signed in, for a day.
func signedIn(t *testing.T) *launcherAPI {
	t.Helper()
	claims := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, time.Now().Add(24*time.Hour).Unix())))
	return &launcherAPI{exeDir: t.TempDir(), username: "Tester", token: "e30." + claims + ".c2ln"}
}

func serveAt(t *testing.T, url *string, h http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(h)
	old := *url
	*url = srv.URL
	t.Cleanup(func() { srv.Close(); *url = old })
}

// The player is asked once whether to keep a copy of the save, and only when
// the server has one to give.
func TestSaveQuestionIsAskedOnce(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	status := http.StatusNotFound
	serveAt(t, &offlineSaveURL, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = io.WriteString(w, `{"format":"dreadnought-revival-save","version":1,"exported_at":"2026-01-02T03:04:05Z"}`)
		}
	})
	a := signedIn(t)
	if a.SaveQuestion()["ask"] != false {
		t.Fatal("asked, but this server has no save copy")
	}
	if loadSettings().OfflineAsked {
		t.Fatal("a server without the copy used up the question")
	}
	status = http.StatusOK
	if (&launcherAPI{}).SaveQuestion()["ask"] != false {
		t.Fatal("asked without a sign-in")
	}
	if a.SaveQuestion()["ask"] != true {
		t.Fatal("not asked")
	}
	if saves, _ := filepath.Glob(filepath.Join(offlineDataDir(), "saves", "*")); len(saves) != 0 {
		t.Fatalf("stored before the player said yes: %v", saves)
	}
	if !a.AnswerSaveQuestion(false) {
		t.Fatal("the answer was not saved")
	}
	if a.SaveQuestion()["ask"] != false || loadSettings().OfflineSync {
		t.Fatal("asked again, or the copy is on after No")
	}
}

// writeTestRelease puts a package and its checksum where a local build looks
// for a release.
func writeTestRelease(t *testing.T, exeDir string) {
	t.Helper()
	folder := filepath.Join(exeDir, testReleaseFolder)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(folder, offline.AssetName))
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, name := range []string{"VERSION", "offline-server.exe", "mmogbrain.exe", "dn-dedicated.exe", "dn_host_loadout.dll", "LICENSE", "NOTICE", "data/table.json"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, "test")
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	raw, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	sums := fmt.Sprintf("%x  %s\n", sha256.Sum256(raw), offline.AssetName)
	if err := os.WriteFile(filepath.Join(folder, "SHA256SUMS.txt"), []byte(sums), 0o600); err != nil {
		t.Fatal(err)
	}
}

func waitDownload(t *testing.T, a *launcherAPI) map[string]any {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if p := a.OfflineProgress(); p["downloading"] == false {
			return p
		}
	}
	t.Fatal("the download did not end")
	return nil
}

// Download, the guard against a running offline server, and removal.
func TestOfflineDownloadAndRemove(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	a := &launcherAPI{exeDir: t.TempDir()}
	writeTestRelease(t, a.exeDir)
	if r := a.OfflineCheck(); r["ok"] != true || r["sizeBytes"].(int64) == 0 {
		t.Fatalf("OfflineCheck = %v", r)
	}

	// An offline server holds its lock file: nothing is put in place.
	data := offlineDataDir()
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(filepath.Join(data, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.CREATE_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !offlineServerRunning(data) {
		t.Fatal("the held lock is not seen")
	}
	a.OfflineDownload()
	if p := waitDownload(t, a); !strings.Contains(fmt.Sprint(p["downloadError"]), "offline game is running") {
		t.Fatalf("downloaded over a running server: %v", p)
	}
	if _, _, ok := a.offlinePackage(); ok {
		t.Fatal("a package is there")
	}
	if r := a.OfflineRemove(false); r["ok"] != false {
		t.Fatalf("removed under a running server: %v", r)
	}
	_ = windows.CloseHandle(h)

	a.OfflineDownload()
	if p := waitDownload(t, a); p["downloadError"] != "" {
		t.Fatalf("download: %v", p)
	}
	dir, _, ok := a.offlinePackage()
	if beside, _ := offlinePackageDirs(a.exeDir); !ok || dir != beside {
		t.Fatalf("package %q %v", dir, ok)
	}
	profile := filepath.Join(data, "profiles", "local.json")
	if err := os.MkdirAll(filepath.Dir(profile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(profile, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := a.OfflineRemove(false); r["ok"] != true || !strings.Contains(fmt.Sprint(r["message"]), "are kept") {
		t.Fatalf("OfflineRemove = %v", r)
	}
	if _, _, ok := a.offlinePackage(); ok {
		t.Error("the package is still there")
	}
	if _, err := os.Stat(profile); err != nil {
		t.Errorf("the profile went without being asked for: %v", err)
	}
	if r := a.OfflineRemove(true); r["ok"] != true {
		t.Fatalf("OfflineRemove(true) = %v", r)
	}
	if _, err := os.Stat(profile); !os.IsNotExist(err) {
		t.Errorf("the profile is still there: %v", err)
	}
}

// "Send offline logs": kept while the server is away, sent at the next
// sign-in with the mark, and nothing secret in them.
func TestSendOfflineLogs(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("COMPUTERNAME", "SECRET-PC")
	a := signedIn(t)
	if r := a.SendOfflineLogs(); r["ok"] != false || !strings.Contains(fmt.Sprint(r["message"]), "no offline game") {
		t.Fatalf("without a game: %v", r)
	}
	if r := (&launcherAPI{}).SendOfflineLogs(); r["ok"] != false || !strings.Contains(fmt.Sprint(r["message"]), "account") {
		t.Fatalf("without an account: %v", r)
	}
	data := offlineDataDir()
	start := time.Now().Add(-time.Minute)
	if _, err := offline.BeginSession(data, start); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(data, "logs"), 0o700); err != nil {
		t.Fatal(err)
	}
	logText := "time=x level=info msg=\"offline line\" host=SECRET-PC\ntime=x level=info msg=recv key=00112233445566778899aabbccddeeff\n"
	if err := os.WriteFile(filepath.Join(data, "logs", "mmogbrain.log"), []byte(logText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := offline.EndSession(data, start.Unix(), time.Now()); err != nil {
		t.Fatal(err)
	}

	up := false
	var got strings.Builder
	serveAt(t, &logUploadURL, func(w http.ResponseWriter, r *http.Request) {
		if !up {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if r.URL.Query().Get("offline") != "1" {
			t.Errorf("sent without the mark: %s", r.URL)
		}
		if strings.HasSuffix(r.URL.Path, "/part") {
			got.WriteString(gunzipped(t, r.Body))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "offline": true, "duplicate": false})
	})
	if r := a.SendOfflineLogs(); r["ok"] != true || r["queued"] != true {
		t.Fatalf("server away: %v", r)
	}
	if n := len(offline.Outbox(data, time.Now())); n != 1 {
		t.Fatalf("%d waiting", n)
	}
	up = true
	other := signedIn(t)
	other.username = "Somebody Else"
	if sent, _ := other.flushOfflineLogs(); sent != 0 {
		t.Fatal("sent with another player's sign-in")
	}
	if sent, err := a.flushOfflineLogs(); sent != 1 || err != nil {
		t.Fatalf("flush: %d %v", sent, err)
	}
	if n := len(offline.Outbox(data, time.Now())); n != 0 {
		t.Errorf("%d still waiting", n)
	}
	text := got.String()
	if !strings.Contains(text, "offline line") || strings.Contains(text, "SECRET-PC") || strings.Contains(text, "00112233445566778899aabbccddeeff") {
		t.Errorf("what was sent: %q", text)
	}
}

func gunzipped(t *testing.T, r io.Reader) string {
	t.Helper()
	zr, err := gzip.NewReader(r)
	if err != nil {
		t.Error(err)
		return ""
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Error(err)
	}
	return string(raw)
}

// The launcher was killed during an offline game: at the next online Play its
// crash report does not go up on its own.
func TestOfflineCrashIsNotSentByItself(t *testing.T) {
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	t.Setenv("ProgramData", t.TempDir())
	var requests int
	serveAt(t, &crashUploadURL, func(w http.ResponseWriter, r *http.Request) { requests++ })
	if _, err := offline.BeginSession(offlineDataDir(), time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	writeCrashReport(t, local, "AppCrash_UE4-DreadGame_offline", time.Now())
	// What Play does before it starts the online game.
	offline.CloseOpenSessions(offlineDataDir(), time.Now())
	a := signedIn(t)
	a.uploadCrashReports(gameSession{late: true}, time.Now().Add(-time.Hour), false)
	if got := loadSettings().CrashesSent; requests != 0 || len(got) != 1 {
		t.Fatalf("%d requests, handled %v", requests, got)
	}
}
