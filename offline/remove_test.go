package offline

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, at string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, at); err != nil {
		t.Skipf("no links here: %v", err)
	}
}

// The mirror holds links into the game. Removing offline mode must not delete
// one file of it.
func TestRemoveDataNeverFollowsIntoTheGame(t *testing.T) {
	game := t.TempDir()
	keep := []string{"Engine/a.txt", "DreadGame/Content/big.pak", "DreadGame/Binaries/Win64/DreadGame-Win64-Shipping.exe"}
	for _, f := range keep {
		write(t, filepath.Join(game, f), "game")
	}
	data := filepath.Join(t.TempDir(), "offline")
	host := filepath.Join(data, "host")
	link(t, filepath.Join(game, "Engine"), filepath.Join(host, "Engine"))
	link(t, filepath.Join(game, "DreadGame", "Content"), filepath.Join(host, "DreadGame", "Content"))
	write(t, filepath.Join(host, "DreadGame", "Binaries", "Win64", "wer.dll"), "mod")
	write(t, filepath.Join(data, "certs", "ca.crt"), "c")
	write(t, filepath.Join(data, "certs", "server.key"), "k")
	write(t, filepath.Join(data, "logs", "battle", "1.log"), "l")
	write(t, filepath.Join(data, "offline-server.log"), "l")
	write(t, filepath.Join(data, "profiles", "local.db"), "p")
	write(t, filepath.Join(data, "saves", "default.json"), "s")

	if !HasProfile(data) {
		t.Fatal("no profile seen")
	}
	if left := RemoveData(data, false); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
	wantOnly(t, data, "profiles", "saves")
	if left := RemoveData(data, true); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
	if _, err := os.Lstat(data); err == nil {
		t.Fatal("the data folder is still there")
	}
	for _, f := range keep {
		if _, err := os.Stat(filepath.Join(game, f)); err != nil {
			t.Fatalf("the game lost %s: %v", f, err)
		}
	}
}

// Even a level of the mirror that is a link (an old or tampered layout) is
// taken away as a link.
func TestRemoveMirrorWithALinkAsItsOwnFolder(t *testing.T) {
	game := t.TempDir()
	write(t, filepath.Join(game, "Binaries", "Win64", "game.exe"), "game")
	write(t, filepath.Join(game, "readme"), "game")
	host := filepath.Join(t.TempDir(), "host")
	link(t, game, filepath.Join(host, "DreadGame"))
	if left := removeMirror(host); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
	for _, f := range []string{"Binaries/Win64/game.exe", "readme"} {
		if _, err := os.Stat(filepath.Join(game, f)); err != nil {
			t.Fatalf("the game lost %s", f)
		}
	}
	top := filepath.Join(t.TempDir(), "host")
	link(t, game, top)
	removeMirror(top)
	if _, err := os.Stat(filepath.Join(game, "readme")); err != nil {
		t.Fatal("removed through a linked root")
	}
}

func TestSessions(t *testing.T) {
	data := t.TempDir()
	write(t, filepath.Join(data, "logs", "mmogbrain.log"), "12345")
	at := time.Unix(1_800_000_000, 0)
	s, err := BeginSession(data, at)
	if err != nil || s.BrainLog != 5 {
		t.Fatalf("%+v %v", s, err)
	}
	// The launcher was killed: the game is open, and everything since its
	// start counts as its own.
	all := Sessions(data)
	if !DuringOffline(all, at.Add(72*time.Hour)) || DuringOffline(all, at.Add(-time.Minute)) {
		t.Fatalf("open game: %+v", all)
	}
	// Before an online game the open one is closed.
	CloseOpenSessions(data, at.Add(time.Hour))
	all = Sessions(data)
	if !DuringOffline(all, at.Add(30*time.Minute)) || DuringOffline(all, at.Add(2*time.Hour)) {
		t.Fatalf("closed game: %+v", all)
	}
	for i := 1; i <= sessionsKeep+3; i++ {
		start := at.Add(time.Duration(i) * 24 * time.Hour)
		if _, err := BeginSession(data, start); err != nil {
			t.Fatal(err)
		}
		if err := EndSession(data, start.Unix(), start.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if all = Sessions(data); len(all) != sessionsKeep || all[len(all)-1].End == 0 {
		t.Fatalf("%d games kept", len(all))
	}
}
