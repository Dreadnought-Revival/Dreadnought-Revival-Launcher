//go:build windows

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Play offline does nothing while a game runs or is being started.
func TestPlayOfflineNeverStartsASecondGame(t *testing.T) {
	for name, a := range map[string]*launcherAPI{
		"starting": {starting: true},
		"running":  {game: &os.Process{}},
		"offline":  {offline: &offlineSession{done: make(chan struct{})}},
	} {
		if r := a.PlayOffline(""); r["ok"] != false || r["error"] != "Dreadnought is already running." {
			t.Errorf("%s: %v", name, r)
		}
	}
}

// The whole of Play offline with a real offline package, this program standing
// in for the game (or the program DN_TEST_FAKE_GAME names, which writes its
// arguments to DN_TEST_ARGS_FILE and ends: under Wine a Go program started
// without standard handles was seen to hang before main). Opt-in: DN_TEST_OFFLINE_EXEDIR is a folder holding the
// package as "offline". It adds that run's certificate authority to the user's
// trusted roots (and Windows asks), so it is for a throwaway account or
// prefix.
func TestPlayOfflineWithThePackage(t *testing.T) {
	exeDir := os.Getenv("DN_TEST_OFFLINE_EXEDIR")
	if exeDir == "" {
		t.Skip("set DN_TEST_OFFLINE_EXEDIR to run this")
	}
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)

	// A game folder as the offline server wants it, with this program as the
	// game.
	game := t.TempDir()
	bin := filepath.Join(game, "DreadGame", "Binaries", "Win64")
	for _, dir := range []string{bin, filepath.Join(game, "Engine"), filepath.Join(game, "DreadGame", "Content")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	stand := os.Getenv("DN_TEST_FAKE_GAME")
	if stand == "" {
		stand = os.Args[0]
	}
	self, err := os.ReadFile(stand)
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(bin, "DreadGame-Win64-Shipping.exe")
	if err := os.WriteFile(exe, self, 0o700); err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(local, "args.txt")
	t.Setenv("DN_TEST_ARGS_FILE", argsFile)

	a := &launcherAPI{exeDir: exeDir, cfg: Config{GamePath: exe, Server: "server.invalid"}}
	r := a.PlayOffline("Offline Tester")
	if r["ok"] != true {
		log, _ := os.ReadFile(filepath.Join(offlineDataDir(), "offline-server.log"))
		t.Fatalf("PlayOffline = %v\n%s", r, log)
	}
	if !a.GameRunning() || !a.OfflineRunning() {
		t.Error("not running while the game is")
	}
	if again := a.PlayOffline(""); again["ok"] != false {
		t.Errorf("a second offline game started: %v", again)
	}
	result := a.WaitGame()
	if result["ok"] != true || result["exitCode"] != 0 || result["crashed"] != false || result["serverStopped"] == true {
		t.Errorf("WaitGame = %v", result)
	}
	if a.GameRunning() || a.OfflineRunning() {
		t.Error("still running after the game closed")
	}

	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("the game was not started: %v", err)
	}
	args := strings.Split(string(raw), "\n")
	for _, want := range []string{"-GatewayAddress=127.0.0.1", "-YFirmamentAddress=127.0.0.1", "-saveddirsuffix=Offline"} {
		if !slices.Contains(args, want) {
			t.Errorf("the game was not given %s: %v", want, args)
		}
	}

	// The certificate authority is trusted and listed, so it can be removed.
	ca, err := os.ReadFile(filepath.Join(offlineDataDir(), "certs", "ca.crt"))
	if err != nil {
		t.Fatal(err)
	}
	der, err := parseCACert(ca)
	if err != nil {
		t.Fatal(err)
	}
	listed := slices.ContainsFunc(loadSettings().Certs, func(c certRecord) bool {
		return c.SHA256 == certHash(der) && c.Server == offlineCertName
	})
	if !caTrusted(der) || !listed {
		t.Errorf("certificate trusted %v, listed %v", caTrusted(der), listed)
	}
	if _, err := removeCertFromStore(certHash(der)); err != nil {
		t.Error(err)
	}

	// The profile is kept until a new one is asked for.
	profile := filepath.Join(offlineDataDir(), "profiles", "local.json")
	if _, err := os.Stat(profile); err != nil {
		t.Fatal(err)
	}
	if r := a.NewOfflineProfile(); r["ok"] != true {
		t.Fatalf("NewOfflineProfile = %v", r)
	}
	if _, err := os.Stat(profile); !os.IsNotExist(err) {
		t.Errorf("the profile is still there: %v", err)
	}
}
