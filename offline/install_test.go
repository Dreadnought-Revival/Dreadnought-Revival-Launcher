package offline

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type entry struct {
	name, body string
	mode       fs.FileMode
}

func zipOf(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func packageZip(t *testing.T, version string, more ...entry) []byte {
	entries := []entry{{name: "data/table.json", body: "{}"}, {name: "VERSION", body: version + "\n"}}
	for _, f := range packageFiles {
		if f != "VERSION" {
			entries = append(entries, entry{name: f, body: f + " " + version})
		}
	}
	return zipOf(t, append(entries, more...)...)
}

// fakeRelease is a release as GitHub serves it. serve, when set, answers the
// archive instead.
type fakeRelease struct {
	archive []byte
	sum     string
	serve   http.HandlerFunc
	server  *httptest.Server
}

func newFakeRelease(t *testing.T, archive []byte) *fakeRelease {
	sum := sha256.Sum256(archive)
	f := &fakeRelease{archive: archive, sum: hex.EncodeToString(sum[:])}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/release":
			_ = json.NewEncoder(w).Encode(Release{Tag: "v1.0.1", Assets: []Asset{
				{Name: AssetName, URL: f.server.URL + "/zip", Size: int64(len(f.archive))},
				{Name: sumsName, URL: f.server.URL + "/sums"}}})
		case "/sums":
			_, _ = w.Write([]byte("0000  other\n" + f.sum + "  " + AssetName + "\n"))
		case "/zip":
			if f.serve != nil {
				f.serve(w, r)
				return
			}
			_, _ = w.Write(f.archive)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeRelease) release(t *testing.T) Release {
	t.Helper()
	rel, err := FetchRelease(context.Background(), f.server.Client(), f.server.URL+"/release", "test")
	if err != nil {
		t.Fatal(err)
	}
	return rel
}

func (f *fakeRelease) install(t *testing.T, ctx context.Context, dir, want string) error {
	return Installer{Client: f.server.Client(), Dir: dir, Want: want}.Install(ctx, f.release(t))
}

// wantOnly checks that parent holds exactly these names: no leftovers.
func wantOnly(t *testing.T, parent string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if strings.Join(got, ",") != strings.Join(names, ",") {
		t.Fatalf("%s holds %v, want %v", parent, got, names)
	}
}

func TestInstallAndUninstall(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "offline")
	var last, total int64
	f := newFakeRelease(t, packageZip(t, "aaa"))
	in := Installer{Client: f.server.Client(), Dir: dir, Want: "aaa", Progress: func(d, n int64) { last, total = d, n }}
	if err := in.Install(context.Background(), f.release(t)); err != nil {
		t.Fatal(err)
	}
	if v, ok := Installed(dir); !ok || v != "aaa" {
		t.Fatalf("installed: %q %v", v, ok)
	}
	if last != int64(len(f.archive)) || total != last {
		t.Fatalf("progress ended at %d of %d, want %d", last, total, len(f.archive))
	}
	wantOnly(t, parent, "offline")

	// A file of the player's own in there stays; everything else goes.
	if err := os.WriteFile(filepath.Join(dir, "mine.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(dir); err != nil {
		t.Fatal(err)
	}
	wantOnly(t, dir, "mine.txt")
	if _, ok := Installed(dir); ok {
		t.Fatal("still installed")
	}
}

func TestInstallUpdatesAnOlderPackage(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "offline")
	old := newFakeRelease(t, packageZip(t, "aaa", entry{name: "gone-in-the-next.txt", body: "x"}))
	if err := old.install(t, context.Background(), dir, "aaa"); err != nil {
		t.Fatal(err)
	}
	if err := newFakeRelease(t, packageZip(t, "bbb")).install(t, context.Background(), dir, "bbb"); err != nil {
		t.Fatal(err)
	}
	if v, _ := Installed(dir); v != "bbb" {
		t.Fatalf("version %q after the update", v)
	}
	if _, err := os.Stat(filepath.Join(dir, "gone-in-the-next.txt")); err == nil {
		t.Fatal("a file of the old package is still there")
	}
	wantOnly(t, parent, "offline")
}

// A download that fails in any way leaves the old package and no leftovers.
func TestFailedInstallKeepsTheOldPackage(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "offline")
	if err := newFakeRelease(t, packageZip(t, "aaa")).install(t, context.Background(), dir, "aaa"); err != nil {
		t.Fatal(err)
	}
	check := func(what string, err error, want string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v, want %q", what, err, want)
		}
		if v, ok := Installed(dir); !ok || v != "aaa" {
			t.Fatalf("%s: the old package is damaged: %q %v", what, v, ok)
		}
		wantOnly(t, parent, "offline")
	}
	ctx := context.Background()

	f := newFakeRelease(t, packageZip(t, "bbb"))
	f.sum = strings.Repeat("0", 64)
	check("wrong hash", f.install(t, ctx, dir, "bbb"), "checksum")

	f = newFakeRelease(t, packageZip(t, "bbb"))
	f.serve = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(f.archive)))
		_, _ = w.Write(f.archive[:len(f.archive)/2])
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler) // the connection drops
	}
	check("cut off", f.install(t, ctx, dir, "bbb"), "broke off")

	f = newFakeRelease(t, packageZip(t, "bbb"))
	f.serve = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(f.archive[:10]) }
	check("short", f.install(t, ctx, dir, "bbb"), "broke off after 10")

	f = newFakeRelease(t, packageZip(t, "ccc"))
	check("another version", f.install(t, ctx, dir, "bbb"), "this launcher needs bbb")

	f = newFakeRelease(t, zipOf(t, entry{name: "VERSION", body: "bbb"}))
	check("incomplete", f.install(t, ctx, dir, "bbb"), "incomplete")

	f = newFakeRelease(t, []byte("not a zip"))
	check("not a zip", f.install(t, ctx, dir, "bbb"), "not a zip")

	f = newFakeRelease(t, packageZip(t, "bbb"))
	err := Installer{Client: f.server.Client(), Dir: dir, Swap: func(func() error) error {
		return errors.New("an offline game is running")
	}}.Install(ctx, f.release(t))
	check("swap while running", err, "is running")

	f = newFakeRelease(t, packageZip(t, "bbb"))
	cancelled, cancel := context.WithCancel(ctx)
	f.serve = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(f.archive[:20])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}
	err = Installer{Client: f.server.Client(), Dir: dir, Progress: func(int64, int64) { cancel() }}.Install(cancelled, f.release(t))
	if !errors.Is(cancelled.Err(), context.Canceled) {
		t.Fatal("not cancelled")
	}
	check("cancel", err, "context canceled")

	old := stallTimeout
	stallTimeout = 200 * time.Millisecond
	defer func() { stallTimeout = old }()
	f = newFakeRelease(t, packageZip(t, "bbb"))
	f.serve = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(f.archive[:20])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}
	check("stalled", f.install(t, ctx, dir, "bbb"), "broke off")

	f = newFakeRelease(t, packageZip(t, "bbb"))
	rel := f.release(t)
	f.server.Close()
	check("no internet", Installer{Client: http.DefaultClient, Dir: dir}.Install(ctx, rel), "cannot be reached")
	if _, err := FetchRelease(ctx, http.DefaultClient, f.server.URL+"/release", "test"); err == nil {
		t.Fatal("a release from nowhere")
	}
}

func TestArchiveCannotLeaveItsFolder(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "launcher")
	dir := filepath.Join(parent, "offline")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, e := range []entry{
		{name: "../evil", body: "x"},
		{name: "data/../../evil", body: "x"},
		{name: "/abs/evil", body: "x"},
		{name: `data\..\..\evil`, body: "x"},
		{name: "C:/evil", body: "x"},
		{name: "data/.. /evil", body: "x"},
		{name: "data/evil.", body: "x"},
		{name: "evil:stream", body: "x"},
		{name: "link", body: "..", mode: fs.ModeSymlink | 0o777},
		{name: "version", body: "twice, in another case"},
		{name: markerName, body: `{"files":["x"]}`},
	} {
		err := newFakeRelease(t, packageZip(t, "aaa", e)).install(t, context.Background(), dir, "aaa")
		if err == nil || !strings.Contains(err.Error(), "archive has") {
			t.Fatalf("%q was accepted: %v", e.name, err)
		}
		wantOnly(t, root, "launcher")
		wantOnly(t, parent)
	}
}

func TestInstallLeavesOtherFoldersAlone(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "offline")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "my-holiday.jpg"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := newFakeRelease(t, packageZip(t, "aaa")).install(t, context.Background(), dir, "aaa")
	if err == nil || !strings.Contains(err.Error(), "other files") {
		t.Fatalf("installed over another folder: %v", err)
	}
	wantOnly(t, dir, "my-holiday.jpg")
	if !errors.Is(Uninstall(dir), ErrNotOurs) {
		t.Fatal("removed a folder the launcher did not write")
	}
	inData := filepath.Join(t.TempDir(), "offline-package")
	if got := Target(dir, inData); got != inData {
		t.Fatalf("target %s, want the data folder", got)
	}
}

// The launcher's folder cannot be written (here: it is not even a folder; a
// test running as root ignores permissions).
func TestTargetForAFolderThatCannotBeWritten(t *testing.T) {
	file := filepath.Join(t.TempDir(), "program-files")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	beside, inData := filepath.Join(file, "offline"), filepath.Join(t.TempDir(), "offline-package")
	if got := Target(beside, inData); got != inData {
		t.Fatalf("target %s", got)
	}
	f := newFakeRelease(t, packageZip(t, "aaa"))
	if err := f.install(t, context.Background(), inData, "aaa"); err != nil {
		t.Fatal(err)
	}
	if dir, v, ok := Choose("aaa", beside, inData); !ok || dir != inData || v != "aaa" {
		t.Fatalf("chose %s %s %v", dir, v, ok)
	}
}

func TestChoosePrefersTheWantedVersion(t *testing.T) {
	a, b := filepath.Join(t.TempDir(), "offline"), filepath.Join(t.TempDir(), "offline")
	for dir, v := range map[string]string{a: "old", b: "new"} {
		if err := newFakeRelease(t, packageZip(t, v)).install(t, context.Background(), dir, v); err != nil {
			t.Fatal(err)
		}
	}
	if dir, _, _ := Choose("new", a, b); dir != b {
		t.Fatalf("chose %s", dir)
	}
	// Without the wanted one (no internet yet) the old one still plays.
	if dir, v, ok := Choose("newer", a, b); !ok || dir != a || v != "old" {
		t.Fatalf("chose %s %s %v", dir, v, ok)
	}
}

func TestRecoverAHalfDoneSwap(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "offline")
	if err := newFakeRelease(t, packageZip(t, "aaa")).install(t, context.Background(), dir, "aaa"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	Recover(dir)
	if v, ok := Installed(dir); !ok || v != "aaa" {
		t.Fatalf("not recovered: %q %v", v, ok)
	}
}
