// Package layouttest renders every screen of launcher.html in a headless
// Chromium, with a stub in place of the launcher, and checks that nothing
// overlaps or is cut off: with the embedded font, with a wide fallback font,
// and in a small window, as the desktop window shows it and as a browser does.
//
// It runs where a Chromium is named:
//
//	CHROME=/path/to/chrome go test ./layouttest
//
// SHOTS=<folder> also writes a screenshot of every case; LAYOUT_CASE=<text>
// runs only the cases whose name holds it.
package layouttest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

var cases = []string{"signin", "signin-error", "reset", "reset-code", "servers", "cert", "cert-failed", "cert-failed-pc", "gwog", "noserver", "home", "settings",
	"savebox", "offline-signin", "offline-missing", "offline-nointernet", "offline-download", "offline-ready",
	"offline-update", "offline-sent", "offline-remove"}

type setup struct {
	name, mode    string
	width, height int
	font, long    bool
}

var setups = []setup{
	{"desktop", "desktop", 1105, 620, true, false},
	{"desktop-fallbackfont", "desktop", 1105, 620, false, true},
	{"desktop-small", "desktop", 830, 466, true, false},
	{"browser", "browser", 1280, 760, true, false},
	{"browser-fallbackfont", "browser", 1280, 760, false, true},
	{"browser-small", "browser", 800, 500, false, true},
}

func TestLayout(t *testing.T) {
	chrome := os.Getenv("CHROME")
	if chrome == "" {
		t.Skip("CHROME is not set")
	}
	read := func(name string) string {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	page, stub := read("../launcher.html"), read("stub.js")
	font := base64.StdEncoding.EncodeToString([]byte(read("../fonts/teko.woff2")))
	shots := os.Getenv("SHOTS")
	dir := t.TempDir()
	// A headless window includes browser chrome: measured, so that the page's
	// viewport is exactly the size a case names.
	runs := 0
	chromium := func(width, height int, extra, file string) (string, error) {
		var out []byte
		var err error
		for attempt := 0; attempt < 2; attempt++ { // headless Chromium hangs now and then
			runs++
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			out, err = exec.CommandContext(ctx, chrome, "--headless=new", "--no-sandbox", "--disable-gpu", "--hide-scrollbars",
				"--force-device-scale-factor=1", fmt.Sprintf("--window-size=%d,%d", width, height), "--virtual-time-budget=5000",
				fmt.Sprintf("--user-data-dir=%s/profile%d", dir, runs), extra, "file://"+file).Output()
			cancel()
			if err == nil {
				break
			}
		}
		return string(out), err
	}
	probe := filepath.Join(dir, "probe.html")
	if err := os.WriteFile(probe, []byte(`<body><script>document.body.textContent = 'size=' + innerWidth + 'x' + innerHeight + ';'</script>`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := chromium(1000, 700, "--dump-dom", probe)
	size := regexp.MustCompile(`size=(\d+)x(\d+);`).FindStringSubmatch(out)
	if err != nil || size == nil {
		t.Fatalf("chromium: %v", err)
	}
	innerW, _ := strconv.Atoi(size[1])
	innerH, _ := strconv.Atoi(size[2])
	chromeW, chromeH := 1000-innerW, 700-innerH
	result := regexp.MustCompile(`(?s)<pre id="layoutcheck"[^>]*>(.*?)</pre>`)
	for _, s := range setups {
		for _, c := range cases {
			name := s.name + "-" + c
			if !strings.Contains(name, os.Getenv("LAYOUT_CASE")) {
				continue
			}
			t.Run(name, func(t *testing.T) {
				p := page
				if s.font {
					p = strings.Replace(p, "/*@font-face*/", "@font-face { font-family:'Teko'; font-weight:300 700; src:url(data:font/woff2;base64,"+font+") format('woff2'); }", 1)
				}
				// The page's own window size in the desktop layout; a browser
				// centres the frame.
				script := fmt.Sprintf("<script>const CASE=%q, MODE=%q, LONG=%v;\n%s</script>", c, s.mode, s.long, stub)
				p = strings.Replace(p, "</title>", "</title>"+script, 1)
				file := filepath.Join(dir, name+".html")
				if err := os.WriteFile(file, []byte(p), 0o600); err != nil {
					t.Fatal(err)
				}
				run := func(extra string) string {
					out, err := chromium(s.width+chromeW, s.height+chromeH, extra, file)
					if err != nil {
						t.Fatalf("chromium: %v", err)
					}
					return out
				}
				m := result.FindStringSubmatch(run("--dump-dom"))
				if m == nil {
					t.Fatal("the check did not run")
				}
				var r struct {
					Font     bool     `json:"font"`
					Problems []string `json:"problems"`
				}
				if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &r); err != nil {
					t.Fatal(err)
				}
				if r.Font != s.font {
					t.Errorf("Teko loaded: %v, want %v", r.Font, s.font)
				}
				for _, problem := range r.Problems {
					t.Error(problem)
				}
				if shots != "" {
					run("--screenshot=" + filepath.Join(shots, name+".png"))
				}
			})
		}
	}
}
