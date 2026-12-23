package offline

// Offline logs waiting to be sent. "Send offline logs" prepares them here,
// redacted, and sends them at once when the server can be reached, else at the
// next online sign-in of the same account. Nothing gets here without the
// button.

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Dreadnought-Revival/Dreadnought-Revival-Launcher/logupload"
)

const (
	outboxName = "outbox"
	queuedFile = "queued.json"
	// OutboxKeep: an older waiting log is thrown away (the server keeps logs
	// this long too).
	OutboxKeep = 30 * 24 * time.Hour
	// outboxMax: at most this many wait; the oldest goes first.
	outboxMax = 3
)

// QueuedPart is one gzip part, its file beside queued.json.
type QueuedPart struct {
	Name   string `json:"name"`
	Raw    int64  `json:"raw"`
	Stored int64  `json:"stored"`
}

// QueuedCrash is one crash report of an offline game.
type QueuedCrash struct {
	Report   string       `json:"report"`
	Modified int64        `json:"modified"`
	Parts    []QueuedPart `json:"parts"`
}

// Queued is one press of the button.
type Queued struct {
	Dir string `json:"-"`
	// Account is who pressed it: only that account's sign-in sends it.
	Account string `json:"account"`
	Created int64  `json:"created"`
	Version string `json:"launcher_version"`
	// Session is the offline game's start, which names the log to the server.
	Session int64         `json:"session"`
	Seconds int64         `json:"seconds"`
	Log     []QueuedPart  `json:"log,omitempty"`
	Crashes []QueuedCrash `json:"crashes,omitempty"`
}

// NewQueued makes an empty folder in the outbox for one press of the button.
func NewQueued(dataDir string) (string, error) {
	root := filepath.Join(dataDir, outboxName)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(root, "q-")
}

// Parts records a manifest's parts, which must be files in dir itself.
func Parts(dir string, m *logupload.Manifest) ([]QueuedPart, error) {
	var out []QueuedPart
	for _, p := range m.Parts {
		rel, err := filepath.Rel(dir, p.Path)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, errors.New("a part is outside its folder")
		}
		out = append(out, QueuedPart{Name: filepath.ToSlash(rel), Raw: p.Raw, Stored: p.Stored})
	}
	return out, nil
}

// Save writes q into its folder, which makes it wait, and drops the oldest
// past the limit.
func (q *Queued) Save(dataDir string) error {
	raw, err := json.Marshal(q)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(q.Dir, queuedFile), raw, 0o600); err != nil {
		return err
	}
	all := Outbox(dataDir, time.Now())
	for i := 0; i < len(all)-outboxMax; i++ {
		q.drop(all[i])
	}
	return nil
}

func (q *Queued) drop(other *Queued) {
	if other.Dir != q.Dir {
		_ = os.RemoveAll(other.Dir)
	}
}

// Outbox lists what waits, oldest first, and throws away what is too old or
// never finished.
func Outbox(dataDir string, now time.Time) []*Queued {
	root := filepath.Join(dataDir, outboxName)
	entries, _ := os.ReadDir(root)
	var out []*Queued
	for _, e := range entries {
		dir := filepath.Join(root, e.Name())
		raw, err := os.ReadFile(filepath.Join(dir, queuedFile))
		q := &Queued{}
		if err != nil || json.Unmarshal(raw, q) != nil {
			// Being prepared right now, or left over from a killed launcher.
			if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > time.Hour {
				_ = os.RemoveAll(dir)
			}
			continue
		}
		if now.Sub(time.Unix(q.Created, 0)) > OutboxKeep {
			_ = os.RemoveAll(dir)
			continue
		}
		q.Dir = dir
		out = append(out, q)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created < out[j].Created })
	return out
}

// For reports whether q waits for this account.
func (q *Queued) For(account string) bool { return strings.EqualFold(q.Account, account) }

func (q *Queued) manifest(parts []QueuedPart) (*logupload.Manifest, error) {
	m := &logupload.Manifest{Dir: q.Dir}
	for _, p := range parts {
		rel := filepath.FromSlash(p.Name)
		if !filepath.IsLocal(rel) {
			return nil, errors.New("a part is outside its folder")
		}
		m.Parts = append(m.Parts, logupload.Part{Path: filepath.Join(q.Dir, rel), Raw: p.Raw, Stored: p.Stored})
		m.Source += p.Raw
	}
	return m, nil
}

// Uploads is where and as whom the outbox is sent.
type Uploads struct {
	Client   *http.Client
	Token    string
	LogURL   string
	CrashURL string
	Attempts int
	Backoff  time.Duration
}

// Send sends q. What the server has taken is removed from q at once, so a
// later try sends only the rest; the folder goes when nothing is left. A piece
// the server will never take is dropped too, and reported.
func (q *Queued) Send(dataDir string, u Uploads) error {
	var refused error
	// taken: true when the piece is finished with, false to keep it.
	taken := func(err error) (bool, error) {
		var r *logupload.RefusedError
		if errors.As(err, &r) {
			refused = err
			return true, nil
		}
		return err == nil, err
	}
	up := func(base string, part url.Values) *logupload.Uploader {
		return &logupload.Uploader{Client: u.Client, Base: base, Token: u.Token, PartQuery: part,
			Offline: true, Attempts: u.Attempts, Backoff: u.Backoff}
	}
	if len(q.Log) > 0 {
		m, err := q.manifest(q.Log)
		if err != nil {
			_ = os.RemoveAll(q.Dir)
			return err
		}
		v := url.Values{}
		v.Set("modified", strconv.FormatInt(q.Session, 10))
		v.Set("seconds", strconv.FormatInt(q.Seconds, 10))
		v.Set("version", q.Version)
		done, err := taken(up(u.LogURL, nil).Upload(m, logupload.NewUploadID(), v))
		if !done {
			return err
		}
		q.Log = nil
		if err := q.Save(dataDir); err != nil {
			return err
		}
	}
	for len(q.Crashes) > 0 {
		c := q.Crashes[0]
		m, err := q.manifest(c.Parts)
		if err != nil {
			_ = os.RemoveAll(q.Dir)
			return err
		}
		v := url.Values{}
		v.Set("report", c.Report)
		v.Set("modified", strconv.FormatInt(c.Modified, 10))
		v.Set("seconds", strconv.FormatInt(q.Seconds, 10))
		v.Set("version", q.Version)
		done, err := taken(up(u.CrashURL, url.Values{"report": {c.Report}}).Upload(m, logupload.NewUploadID(), v))
		if !done {
			return err
		}
		q.Crashes = q.Crashes[1:]
		if err := q.Save(dataDir); err != nil {
			return err
		}
	}
	_ = os.RemoveAll(q.Dir)
	return refused
}
