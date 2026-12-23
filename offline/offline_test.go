package offline

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const aSave = `{"format":"dreadnought-revival-save","version":1,"exported_at":"2026-01-02T03:04:05Z","tables":{}}`

func TestFetchSaveOnlyDownloads(t *testing.T) {
	answer, status := aSave, http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// One way: a read, with nothing in it.
		if body, _ := io.ReadAll(r.Body); r.Method != http.MethodGet || len(body) != 0 {
			t.Errorf("%s with %d bytes", r.Method, len(body))
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("authorization %q", r.Header.Get("Authorization"))
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	path := SaveFile(t.TempDir(), "")
	if err := FetchSave(srv.Client(), srv.URL, "tok", path); err != nil {
		t.Fatal(err)
	}
	if at, ok := SaveDate(path); !ok || at.UTC().Format(time.RFC3339) != "2026-01-02T03:04:05Z" {
		t.Errorf("date %v %v", at, ok)
	}
	// Nothing but a whole save copy replaces the one there is.
	for _, c := range []struct {
		status int
		answer string
	}{
		{http.StatusOK, "<html>captive portal</html>"},
		{http.StatusOK, aSave[:40]},
		{http.StatusOK, `{"format":"something else","version":1}`},
		{http.StatusOK, aSave + strings.Repeat(" ", saveLimit)},
		{http.StatusNotFound, ""},
		{http.StatusTooManyRequests, ""},
		{http.StatusForbidden, ""},
	} {
		status, answer = c.status, c.answer
		err := FetchSave(srv.Client(), srv.URL, "tok", path)
		if err == nil {
			t.Errorf("%d %.20q accepted", c.status, c.answer)
		}
		if (c.status == http.StatusNotFound) != errors.Is(err, ErrNoSave) {
			t.Errorf("%d: %v", c.status, err)
		}
		if raw, _ := os.ReadFile(path); string(raw) != aSave {
			t.Fatalf("%d %.20q changed the copy", c.status, c.answer)
		}
	}
	if err := FetchSave(srv.Client(), srv.URL, "", path); err == nil {
		t.Error("fetched without a sign-in")
	}
}

func TestSaveFileNamesStayInTheFolder(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"", "friend.example", `..\..\x`, "../../x", "a:b"} {
		p := SaveFile(dir, key)
		if filepath.Dir(p) != filepath.Join(dir, "saves") || strings.ContainsAny(filepath.Base(p), `/\:`) {
			t.Errorf("%q -> %s", key, p)
		}
	}
}

// TestHelperServer is the offline server of the tests below: this test
// program run again.
func TestHelperServer(t *testing.T) {
	mode := os.Getenv("OFFLINE_HELPER")
	if mode == "" {
		t.Skip("the helper process of other tests")
	}
	ready := `{"event":"ready","gateway_host":"127.0.0.1","gateway_port":"1","firmament_host":"127.0.0.1","firmament_port":"2","http":"http://127.0.0.1:3","token":"t","username":"Tester"}`
	switch mode {
	case "error":
		fmt.Println(`{"event":"error","error":"no game"}`)
		os.Exit(1)
	case "silent":
		os.Exit(3)
	case "elsewhere":
		fmt.Println(strings.Replace(ready, `"gateway_host":"127.0.0.1"`, `"gateway_host":"10.0.0.1"`, 1))
	case "hang":
		time.Sleep(time.Minute)
	default:
		fmt.Println("starting...") // anything else on the way is skipped
		fmt.Println(ready)
	}
	lines := bufio.NewScanner(os.Stdin)
	for lines.Scan() {
		if lines.Text() == "stop" && mode != "deaf" {
			break
		}
	}
	if mode == "deaf" {
		time.Sleep(time.Minute)
	}
	fmt.Println(`{"event":"stopped"}`)
	os.Exit(0)
}

func helper(mode string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=TestHelperServer$")
	cmd.Env = append(os.Environ(), "OFFLINE_HELPER="+mode)
	return cmd
}

func stopped(t *testing.T, s *Server) {
	t.Helper()
	select {
	case <-s.Done():
	default:
		t.Error("the server still runs")
	}
}

func TestStartAndStop(t *testing.T) {
	s, ready, err := Start(helper("ok"), 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if ready.Username != "Tester" || ready.Token != "t" || ready.GatewayPort != "1" {
		t.Errorf("ready %+v", ready)
	}
	s.Stop(30 * time.Second)
	stopped(t, s)

	// One that does not listen is ended.
	if s, _, err = Start(helper("deaf"), 30*time.Second); err != nil {
		t.Fatal(err)
	}
	s.Stop(200 * time.Millisecond)
	stopped(t, s)
}

func TestStartFailures(t *testing.T) {
	for mode, want := range map[string]string{
		"error":     "no game",
		"silent":    "without saying why",
		"elsewhere": "unexpected answer",
	} {
		if _, _, err := Start(helper(mode), 30*time.Second); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", mode, err)
		}
	}
	if _, _, err := Start(helper("hang"), 200*time.Millisecond); err == nil || !strings.Contains(err.Error(), "in time") {
		t.Errorf("hang: %v", err)
	}
}

func TestCopySettings(t *testing.T) {
	data := t.TempDir()
	from := filepath.Join(data, "Saved", "Config", "WindowsNoEditor")
	to := filepath.Join(data, "Saved_Offline", "Config", "WindowsNoEditor")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := CopySettings(data); err != nil {
		t.Fatal(err) // no settings yet
	}
	write(filepath.Join(from, "Input.ini"), "online")
	write(filepath.Join(from, "GameUserSettings.ini"), "online")
	write(filepath.Join(from, "Other.ini"), "online")
	write(filepath.Join(to, "Input.ini"), "offline")
	if err := CopySettings(data); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"Input.ini": "offline", "GameUserSettings.ini": "online", "Other.ini": ""} {
		raw, _ := os.ReadFile(filepath.Join(to, name))
		if string(raw) != want {
			t.Errorf("%s = %q, want %q", name, raw, want)
		}
	}
}
