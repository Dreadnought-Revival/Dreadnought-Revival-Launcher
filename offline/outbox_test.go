package offline

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Dreadnought-Revival/Dreadnought-Revival-Launcher/logupload"
)

// logServer is the two chunked upload endpoints. old answers like a server
// that does not know the offline mark.
type logServer struct {
	old    bool
	status int // for every request, when set
	seen   []string
}

func (s *logServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.seen = append(s.seen, r.URL.Path+"?"+r.URL.RawQuery)
	switch {
	case s.status != 0:
		w.WriteHeader(s.status)
	case s.old:
		_, _ = w.Write([]byte(`{"ok":true,"id":1,"duplicate":false}`))
	default:
		_, _ = w.Write([]byte(`{"ok":true,"id":1,"duplicate":false,"offline":` + strconv.FormatBool(r.URL.Query().Get("offline") == "1") + `}`))
	}
}

func queue(t *testing.T, data, account string, created time.Time) *Queued {
	t.Helper()
	dir, err := NewQueued(data)
	if err != nil {
		t.Fatal(err)
	}
	part := func(sub string) []QueuedPart {
		p := filepath.Join(dir, sub)
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		src := filepath.Join(dir, sub+".src")
		write(t, src, "a line\n")
		m, err := logupload.Spool(src, p, nil, logupload.Options{})
		if err != nil {
			t.Fatal(err)
		}
		parts, err := Parts(dir, m)
		if err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(src)
		return parts
	}
	q := &Queued{Dir: dir, Account: account, Created: created.Unix(), Session: 1234, Seconds: 9, Version: "1.0.1",
		Log: part("log"), Crashes: []QueuedCrash{{Report: "report-1", Modified: 1240, Parts: part("crash")}}}
	if err := q.Save(data); err != nil {
		t.Fatal(err)
	}
	return q
}

func TestOutboxWaitsForTheServer(t *testing.T) {
	data := t.TempDir()
	queue(t, data, "Captain", time.Now())
	s := &logServer{}
	srv := httptest.NewServer(s)
	to := func(url string) Uploads {
		return Uploads{Client: http.DefaultClient, Token: "t", LogURL: url + "/log", CrashURL: url + "/crash", Attempts: 1, Backoff: time.Millisecond}
	}
	only := func() *Queued {
		t.Helper()
		all := Outbox(data, time.Now())
		if len(all) != 1 {
			t.Fatalf("%d waiting", len(all))
		}
		return all[0]
	}

	// Not reachable: everything stays.
	q := only()
	if !q.For("captain") || q.For("other") {
		t.Fatal("wrong account")
	}
	if err := q.Send(data, to("http://127.0.0.1:1")); err == nil {
		t.Fatal("sent to nowhere")
	}
	// A server that does not know the mark: nothing is committed there.
	s.old = true
	if err := only().Send(data, to(srv.URL)); !errors.Is(err, logupload.ErrNotSupported) {
		t.Fatalf("old server: %v", err)
	}
	if len(s.seen) != 1 || !strings.Contains(s.seen[0], "/log/part") {
		t.Fatalf("old server got %v", s.seen)
	}
	if q = only(); len(q.Log) == 0 || len(q.Crashes) != 1 {
		t.Fatal("dropped what was not sent")
	}
	// Reachable: log and crash report go, both marked, and the folder is gone.
	s.old, s.seen = false, nil
	if err := q.Send(data, to(srv.URL)); err != nil {
		t.Fatal(err)
	}
	if len(s.seen) != 4 {
		t.Fatalf("requests: %v", s.seen)
	}
	for _, req := range s.seen {
		if !strings.Contains(req, "offline=1") {
			t.Fatalf("not marked: %s", req)
		}
	}
	if !strings.Contains(s.seen[1], "modified=1234") || !strings.Contains(s.seen[2], "report=report-1") {
		t.Fatalf("requests: %v", s.seen)
	}
	if _, err := os.Stat(q.Dir); err == nil || len(Outbox(data, time.Now())) != 0 {
		t.Fatal("still waiting")
	}
	srv.Close()
}

func TestOutboxDropsWhatTheServerRefusesAndWhatIsOld(t *testing.T) {
	data := t.TempDir()
	q := queue(t, data, "a", time.Now())
	srv := httptest.NewServer(&logServer{status: http.StatusRequestEntityTooLarge})
	defer srv.Close()
	var refused *logupload.RefusedError
	err := q.Send(data, Uploads{Client: http.DefaultClient, Token: "t", LogURL: srv.URL, CrashURL: srv.URL, Attempts: 1})
	if !errors.As(err, &refused) || len(Outbox(data, time.Now())) != 0 {
		t.Fatalf("refused: %v, %d waiting", err, len(Outbox(data, time.Now())))
	}

	queue(t, data, "a", time.Now().Add(-OutboxKeep-time.Hour))
	if n := len(Outbox(data, time.Now())); n != 0 {
		t.Fatalf("an old log still waits (%d)", n)
	}
	for i := 0; i < outboxMax+2; i++ {
		queue(t, data, "a", time.Now().Add(time.Duration(i)*time.Second))
	}
	if n := len(Outbox(data, time.Now())); n != outboxMax {
		t.Fatalf("%d waiting, want %d", n, outboxMax)
	}
}
