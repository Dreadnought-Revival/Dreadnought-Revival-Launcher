package offline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dreadnought-Revival/Dreadnought-Revival-Launcher/logupload"
)

// Made-up secrets in the shapes the offline server and the game log them in.
const (
	fakeKey    = "00112233445566778899aabbccddeeff"
	fakeSecret = "9f8e7d6c5b4a39281706f5e4d3c2b1a09f8e7d6c5b4a39281706f5e4d3c2b1a0"
	fakeToken  = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ0ZXN0In0.c2lnbmF0dXJl"
)

func TestBundleLeavesOutKeysPacketsAndNames(t *testing.T) {
	data := t.TempDir()
	game := filepath.Join(t.TempDir(), "Logs")
	start := time.Now().Add(-time.Minute)

	before := `{"msg":"from the game before","level":"info"}` + "\n"
	write(t, filepath.Join(data, "logs", "mmogbrain.log"), before+strings.Join([]string{
		`{"level":"info","msg":"kept: client disconnected","request":"` + fakeKey + `"}`,
		`{"key":"` + fakeKey + `","level":"info","msg":"mmog: initialized application decryptor"}`,
		`{"bytes":4,"hex":"67501234","level":"info","msg":"mmog: raw bytes received","text":"gP secretchat"}`,
		`{"level":"info","msg":"firmament: received auth payload","payload":"{\"name\":\"secretchat\"}"}`,
		`{"level":"info","msg":"x","token":"abc.def"}`,
		`{"level":"info","msg":"dump ` + fakeSecret + `"}`,
	}, "\n")+"\n")
	write(t, filepath.Join(data, "logs", "mmogbrain.out.log"), strings.Join([]string{
		`time="2026-01-01T00:00:00Z" level=info msg="kept: stderr line" pid=1`,
		`time="2026-01-01T00:00:00Z" level=info msg="mmog: decrypted application bytes" bytes=3 hex=675012 text="secretchat"`,
		`time="2026-01-01T00:00:00Z" level=info msg="key" key=` + fakeKey,
		`JWT_SECRET=` + fakeSecret,
		`X-Internal-Key: shortkey123`,
		`-----BEGIN EC PRIVATE KEY-----`,
		`MHcCAQEEIsecretpem`,
		`-----END EC PRIVATE KEY-----`,
		`kept: after the block`,
		strings.Repeat("A long dump secretchat ", 2000),
	}, "\r\n")+"\r\n")
	write(t, filepath.Join(data, "offline-server.log"), "kept: supervisor ready for FAKEPC123 in C:\\users\\Jane Doe\\AppData and Z:\\home\\janedoe\\Games\n")
	write(t, filepath.Join(data, "logs", "dn-dedicated.out.log"), "kept: dedicated\nADMIN_KEY="+fakeSecret+"\n")
	write(t, filepath.Join(data, "logs", "battle", "1.log"), "kept: battle Authorization: Bearer "+fakeToken+"\nbytes "+fakeSecret+"\n")
	write(t, filepath.Join(game, "DreadGame.log"), "LogInit: Computer: FAKEPC123\nLogInit: User: janedoe\nkept: game text=hello\nLogWeb: Bearer "+fakeToken+"\n")
	// Left from an earlier game.
	write(t, filepath.Join(data, "logs", "battle", "0.log"), "stale battle log\n")
	old := start.Add(-24 * time.Hour)
	if err := os.Chtimes(filepath.Join(data, "logs", "battle", "0.log"), old, old); err != nil {
		t.Fatal(err)
	}

	sources := SessionLogs(data, game, Session{Start: start.Unix(), BrainLog: int64(len(before))})
	dst := filepath.Join(t.TempDir(), "bundle.log")
	red := logupload.NewRedactor("FAKEPC123", `C:\users\Jane Doe`)
	n, err := Bundle(dst, []string{"header line"}, sources, red)
	if err != nil || n != 6 {
		t.Fatalf("%d files, %v", n, err)
	}
	raw, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, bad := range []string{fakeKey + `","level`, "key=" + fakeKey, fakeSecret, fakeToken, "eyJhbGci", "67501234", "675012 ",
		"secretchat", "secretpem", "abc.def", "shortkey123", "FAKEPC123", "Jane Doe", "janedoe", "from the game before", "stale battle"} {
		if strings.Contains(text, bad) {
			t.Errorf("the bundle holds %q", bad)
		}
	}
	for _, good := range []string{"header line", "kept: client disconnected", "kept: stderr line", "kept: after the block",
		"kept: supervisor", `Z:\home\<user>\Games`, "kept: dedicated", "kept: battle", "kept: game text=hello", "left out",
		"===== mmogbrain.log =====", "===== battle server: 1.log ====="} {
		if !strings.Contains(text, good) {
			t.Errorf("the bundle lacks %q", good)
		}
	}
	if t.Failed() {
		t.Log(text)
	}
}

func TestBundleKeepsTheEndOfALongLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.log")
	write(t, path, "first line\n"+strings.Repeat("filler filler\n", 1000)+"last line\n")
	dst := filepath.Join(t.TempDir(), "bundle.log")
	if _, err := Bundle(dst, nil, []LogSource{{Label: "x", Path: path, Head: 20, Tail: 100}}, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(dst)
	if s := string(raw); !strings.Contains(s, "first line") || !strings.Contains(s, "last line") || !strings.Contains(s, "cut here") || len(s) > 500 {
		t.Fatalf("%d bytes: %s", len(s), s)
	}
}
