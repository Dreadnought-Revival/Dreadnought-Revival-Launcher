package offline

// "Send offline logs": the last offline game's logs as one text, without what
// must not leave the PC. It is sent only when the player presses the button.
//
// mmogbrain logs session cipher keys and whole packets, as hex and as text
// (response_connection.go, firmament.go). Those lines are left out entirely,
// not masked: a packet holds whatever the game sent. The redaction of the
// online game log (computer name, user name, tokens) applies on top.

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Dreadnought-Revival/Dreadnought-Revival-Launcher/logupload"
)

const (
	// Of each log file at most this much is taken, from its end.
	logTail     = 8 << 20
	gameLogTail = 28 << 20
	gameLogHead = 4 << 20
	// A longer line in a server log is a dump of something.
	longLine = 16 << 10
	// battleLogs: the newest of the battle server's logs.
	battleLogs = 3
)

var (
	// A log field that holds a key, a packet or a credential, as JSON (the
	// file log) or as name=value (stderr).
	secretField = regexp.MustCompile(`(?i)(?:"(?:hex|key|text|payload|token|ticket|jwt|password|secret|raw)"\s*:|(?:^|[\s{,?&-])(?:hex|key|text|payload|token|ticket|jwt|password|secret|raw)=)`)
	secretName  = regexp.MustCompile(`(?i)[A-Z0-9_-]*(?:SECRET|_KEY|-KEY|TOKEN|PASSWORD)\s*[=:]`)
	// 20 bytes or more in a row: the offline server's secrets are 32 bytes,
	// and packets are longer. Request and player ids (16 bytes) stay.
	longHex = regexp.MustCompile(`[0-9A-Fa-f]{40,}`)
	// A Linux account name, which the Windows rules do not know (offline mode
	// runs under Wine and Proton, where Z: is the Linux file system).
	linuxHome = regexp.MustCompile(`(?i)([\\/]+(?:home|run[\\/]+media|media)[\\/]+)[^\\/\r\n"'<>|?*]+`)
)

// LogSource is one file of the bundle.
type LogSource struct {
	Label, Path string
	// From skips what was there before this game.
	From int64
	// Server marks a log of the offline server, where lines with keys or
	// packets are left out.
	Server bool
	// Head and Tail are how much of a long file is kept.
	Head, Tail int64
}

// SessionLogs are the log files of the offline game s. gameLogs is the offline
// game's Saved\Logs folder.
func SessionLogs(dataDir, gameLogs string, s Session) []LogSource {
	var out []LogSource
	since := time.Unix(s.Start-2, 0)
	fresh := func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && info.Mode().IsRegular() && !info.ModTime().Before(since)
	}
	add := func(src LogSource) {
		if src.Tail == 0 {
			src.Tail = logTail
		}
		if fresh(src.Path) {
			out = append(out, src)
		}
	}
	if gameLogs != "" {
		add(LogSource{Label: "game: DreadGame.log", Path: filepath.Join(gameLogs, "DreadGame.log"), Head: gameLogHead, Tail: gameLogTail})
	}
	add(LogSource{Label: "offline-server.log", Path: filepath.Join(dataDir, "offline-server.log"), Server: true})
	logs := filepath.Join(dataDir, "logs")
	add(LogSource{Label: "mmogbrain.out.log", Path: filepath.Join(logs, "mmogbrain.out.log"), Server: true})
	add(LogSource{Label: "mmogbrain.log", Path: filepath.Join(logs, "mmogbrain.log"), From: s.BrainLog, Server: true})
	add(LogSource{Label: "dn-dedicated.out.log", Path: filepath.Join(logs, "dn-dedicated.out.log"), Server: true})

	entries, _ := os.ReadDir(filepath.Join(logs, "battle"))
	type file struct {
		name string
		at   time.Time
	}
	var battle []file
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && !info.ModTime().Before(since) {
			battle = append(battle, file{e.Name(), info.ModTime()})
		}
	}
	sort.Slice(battle, func(i, j int) bool { return battle[i].at.After(battle[j].at) })
	for i, f := range battle {
		if i == battleLogs {
			break
		}
		add(LogSource{Label: "battle server: " + f.name, Path: filepath.Join(logs, "battle", f.name)})
	}
	return out
}

// Bundle writes the sources into dst, redacted. It returns how many it wrote.
func Bundle(dst string, header []string, sources []LogSource, red *logupload.Redactor) (n int, err error) {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(dst)
		}
	}()
	w := bufio.NewWriter(out)
	for _, line := range header {
		fmt.Fprintf(w, "%s\n", redactLine([]byte(line), red))
	}
	for _, src := range sources {
		fmt.Fprintf(w, "\n===== %s =====\n", redactLine([]byte(src.Label), red))
		if err := appendLog(w, src, red); err != nil {
			fmt.Fprintf(w, "[launcher: could not read this file]\n")
			continue
		}
		n++
	}
	return n, w.Flush()
}

func redactLine(line []byte, red *logupload.Redactor) []byte {
	if red != nil {
		line = red.Apply(line)
	}
	return linuxHome.ReplaceAll(line, []byte("${1}<user>"))
}

// secretLine reports whether a line must not be sent at all.
func secretLine(line []byte, server bool) bool {
	if longHex.Match(line) {
		return true
	}
	return server && (secretField.Match(line) || secretName.Match(line))
}

func appendLog(w *bufio.Writer, src LogSource, red *logupload.Redactor) error {
	f, err := os.Open(src.Path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	from, size := src.From, info.Size()
	if from < 0 || from > size {
		from = 0 // the file was started afresh
	}
	copyPart := func(at, end int64, skipFirst bool) error {
		return appendLines(w, io.NewSectionReader(f, at, end-at), src.Server, skipFirst, red)
	}
	if size-from <= src.Head+src.Tail {
		return copyPart(from, size, false)
	}
	if src.Head > 0 {
		if err := copyPart(from, from+src.Head, false); err != nil {
			return err
		}
	}
	fmt.Fprintf(w, "\n[launcher: %d bytes of this log cut here]\n", size-from-src.Head-src.Tail)
	return copyPart(size-src.Tail, size, true)
}

func appendLines(w *bufio.Writer, r io.Reader, server, skipFirst bool, red *logupload.Redactor) error {
	in := bufio.NewReaderSize(r, longLine)
	dropped, inKey := 0, false
	for {
		line, err := in.ReadSlice('\n')
		long := errors.Is(err, bufio.ErrBufferFull)
		for errors.Is(err, bufio.ErrBufferFull) { // the rest of a long line
			_, err = in.ReadSlice('\n')
		}
		if len(line) > 0 {
			text := bytes.TrimRight(line, "\r\n")
			switch {
			case skipFirst: // the probably partial line a tail begins with
				skipFirst = false
			case strings.Contains(string(text), "-----BEGIN"):
				inKey = !strings.Contains(string(text), "-----END")
				dropped++
			case inKey:
				inKey = !strings.Contains(string(text), "-----END")
				dropped++
			case long || secretLine(text, server):
				dropped++
			default:
				_, _ = w.Write(redactLine(append([]byte(nil), text...), red))
				_ = w.WriteByte('\n')
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	if dropped > 0 {
		fmt.Fprintf(w, "[launcher: %d lines with keys, packets or very long dumps left out]\n", dropped)
	}
	return nil
}
