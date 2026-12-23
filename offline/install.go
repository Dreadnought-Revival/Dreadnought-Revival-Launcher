package offline

// Downloading the offline package. A launcher release carries it as one asset,
// built by release.yml from the server repository at the commit in
// OFFLINE_REF. It is downloaded only when the player asks, checked against the
// release's SHA256SUMS.txt the way the launcher checks its own update
// (update_windows.go), unpacked into a new folder and then swapped in, so a
// download that fails or is cancelled leaves the old package as it was.
//
// GitHub is not our server: this works while ours is down.

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// AssetName is the offline package in a launcher release.
	AssetName = "Dreadnought-Revival-offline.zip"
	sumsName  = "SHA256SUMS.txt"

	// The package is about 20 MB (45 MB unpacked); these stop a broken or
	// hostile archive from filling the disk.
	maxZip      = 256 << 20
	maxFile     = 256 << 20
	maxUnpacked = 768 << 20
	maxEntries  = 5000

	// markerName lists the files the launcher wrote into a package folder, so
	// that removing offline mode deletes those and nothing else.
	markerName = "launcher-installed.json"

	downloadPrefix = ".offline-download-"
	unpackPrefix   = ".offline-new-"
)

// stallTimeout ends a download that stops moving. A variable for the tests.
var stallTimeout = time.Minute

// Asset is one file of a release.
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// Release is what GitHub says about one release.
type Release struct {
	Tag    string  `json:"tag_name"`
	Assets []Asset `json:"assets"`
}

// Asset finds a release's file by name.
func (r Release) Asset(name string) (Asset, bool) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

// ErrUnreachable: no answer from GitHub.
var ErrUnreachable = errors.New("GitHub cannot be reached")

// ErrNoPackage: the release has no offline package.
var ErrNoPackage = errors.New("this launcher version's release has no offline package")

func get(ctx context.Context, client *http.Client, url, agent string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", agent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, ErrNoPackage
		}
		return nil, fmt.Errorf("GitHub answered HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

// FetchRelease reads a release from GitHub's API.
func FetchRelease(ctx context.Context, client *http.Client, url, agent string) (Release, error) {
	var rel Release
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := get(ctx, client, url, agent)
	if err != nil {
		return rel, err
	}
	defer func() { _ = resp.Body.Close() }()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return rel, fmt.Errorf("release info: %w", err)
	}
	return rel, nil
}

// Installer puts the offline package of a release into Dir.
type Installer struct {
	Client *http.Client
	Agent  string
	Dir    string
	// Want is the package version that belongs to this launcher ("" = any).
	Want string
	// Progress is told how much of the archive has arrived.
	Progress func(done, total int64)
	// Swap runs the exchange of the folders. The launcher refuses it here
	// while an offline server runs.
	Swap func(swap func() error) error
}

// Install downloads, checks, unpacks and swaps in the package.
func (in Installer) Install(ctx context.Context, rel Release) error {
	zipAsset, ok1 := rel.Asset(AssetName)
	sumsAsset, ok2 := rel.Asset(sumsName)
	if !ok1 || !ok2 {
		return ErrNoPackage
	}
	if err := checkTarget(in.Dir); err != nil {
		return err
	}
	parent := filepath.Dir(in.Dir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return fmt.Errorf("make %s: %w", parent, err)
	}
	sweepInstallLeftovers(parent)

	want, err := in.checksum(ctx, sumsAsset.URL)
	if err != nil {
		return err
	}
	archive, got, err := in.download(ctx, zipAsset, parent)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(archive) }()
	if got != want {
		return errors.New("the download does not match the release's checksum")
	}

	tmp, err := os.MkdirTemp(parent, unpackPrefix)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }() // gone already after a swap
	files, err := unpack(ctx, archive, tmp)
	if err != nil {
		return err
	}
	if err := checkPackage(tmp, files, in.Want); err != nil {
		return err
	}
	marker, err := json.Marshal(installed{Files: files})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, markerName), marker, 0o600); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	swap := in.Swap
	if swap == nil {
		swap = func(f func() error) error { return f() }
	}
	return swap(func() error { return swapDirs(tmp, in.Dir, files) })
}

// checkTarget refuses a folder that holds something else: the launcher may sit
// in a folder where "offline" is the player's own.
func checkTarget(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && len(entries) == 0) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s cannot be used: %w", dir, err)
	}
	if !looksLikePackage(dir) {
		return fmt.Errorf("%s holds other files; it is left alone", dir)
	}
	return nil
}

func looksLikePackage(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, markerName)); err == nil {
		return true
	}
	_, ok := Installed(dir)
	return ok
}

func sweepInstallLeftovers(parent string) {
	entries, _ := os.ReadDir(parent)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), downloadPrefix) && !strings.HasPrefix(e.Name(), unpackPrefix) {
			continue
		}
		// Old ones only: another launcher may be downloading right now.
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 2*time.Hour {
			_ = os.RemoveAll(filepath.Join(parent, e.Name()))
		}
	}
}

func (in Installer) checksum(ctx context.Context, url string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := get(ctx, in.Client, url, in.Agent)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	sums, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return "", err
	}
	return sumFor(sums, AssetName)
}

// sumFor finds name's hash in sha256sum output ("<hex>  <name>").
func sumFor(sums []byte, name string) (string, error) {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && len(f[0]) == 64 {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("%s lists no %s", sumsName, name)
}

// download saves the archive beside the target and returns its SHA-256.
func (in Installer) download(ctx context.Context, asset Asset, dir string) (path, sum string, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stall := time.AfterFunc(stallTimeout, cancel)
	defer stall.Stop()

	resp, err := get(ctx, in.Client, asset.URL, in.Agent)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	total := asset.Size
	if total <= 0 {
		total = resp.ContentLength
	}
	if total > maxZip {
		return "", "", errors.New("the download is too large")
	}
	f, err := os.CreateTemp(dir, downloadPrefix)
	if err != nil {
		return "", "", fmt.Errorf("cannot write in %s: %w", dir, err)
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(f.Name())
			path, sum = "", ""
		}
	}()
	h := sha256.New()
	var done int64
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			stall.Reset(stallTimeout)
			if done += int64(n); done > maxZip {
				return "", "", errors.New("the download is too large")
			}
			h.Write(buf[:n])
			if _, err := f.Write(buf[:n]); err != nil {
				return "", "", err
			}
			if in.Progress != nil {
				in.Progress(done, total)
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return "", "", fmt.Errorf("the download broke off: %w", rerr)
		}
	}
	if asset.Size > 0 && done != asset.Size {
		return "", "", fmt.Errorf("the download broke off after %d of %d bytes", done, asset.Size)
	}
	return f.Name(), hex.EncodeToString(h.Sum(nil)), nil
}

// safeName reports whether an archive entry stays inside the folder it is
// unpacked into, on Windows as well.
func safeName(name string) bool {
	if name == "" || strings.ContainsAny(name, "\\:\x00<>\"|?*") || strings.HasPrefix(name, "/") {
		return false
	}
	for _, part := range strings.Split(strings.TrimSuffix(name, "/"), "/") {
		// Windows drops a trailing dot or space, which would make ".. " a way up.
		if part == "" || part == "." || part == ".." || strings.TrimRight(part, ". ") != part {
			return false
		}
	}
	return filepath.IsLocal(filepath.FromSlash(strings.TrimSuffix(name, "/")))
}

// unpack writes the archive's files into dir and returns their names.
func unpack(ctx context.Context, archive, dir string) ([]string, error) {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return nil, fmt.Errorf("the download is not a zip file: %w", err)
	}
	defer func() { _ = zr.Close() }()
	if len(zr.File) == 0 || len(zr.File) > maxEntries {
		return nil, errors.New("the archive has an unexpected number of files")
	}
	// All names and sizes are checked before anything is written.
	var total uint64
	seen := map[string]bool{}
	for _, f := range zr.File {
		key := strings.ToLower(strings.TrimSuffix(f.Name, "/"))
		if !safeName(f.Name) || seen[key] || strings.EqualFold(f.Name, markerName) {
			return nil, fmt.Errorf("the archive has a file it must not have: %q", f.Name)
		}
		seen[key] = true
		if m := f.Mode(); !m.IsRegular() && !m.IsDir() {
			return nil, fmt.Errorf("the archive has a link or device: %q", f.Name)
		}
		if f.UncompressedSize64 > maxFile {
			return nil, fmt.Errorf("%q is too large", f.Name)
		}
		if total += f.UncompressedSize64; total > maxUnpacked {
			return nil, errors.New("the archive is too large")
		}
	}
	var names []string
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		target := filepath.Join(dir, filepath.FromSlash(f.Name))
		if f.Mode().IsDir() {
			if err := os.MkdirAll(target, 0o700); err != nil {
				return nil, err
			}
			continue
		}
		if err := unpackFile(f, target); err != nil {
			return nil, fmt.Errorf("unpack %s: %w", f.Name, err)
		}
		names = append(names, f.Name)
	}
	sort.Strings(names)
	return names, nil
}

func unpackFile(f *zip.File, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	// The header's size is the archive's word; the limit holds anyway.
	n, err := io.Copy(out, io.LimitReader(in, int64(f.UncompressedSize64)+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && uint64(n) != f.UncompressedSize64 {
		err = errors.New("wrong size")
	}
	return err
}

// packageFiles are the files a package must have.
var packageFiles = []string{"VERSION", "offline-server.exe", "mmogbrain.exe", "dn-dedicated.exe",
	"dn_host_loadout.dll", "LICENSE", "NOTICE"}

func checkPackage(dir string, files []string, want string) error {
	have := map[string]bool{}
	data := false
	for _, f := range files {
		have[f] = true
		data = data || strings.HasPrefix(f, "data/")
	}
	for _, f := range packageFiles {
		if !have[f] {
			return fmt.Errorf("the package is incomplete: %s is missing", f)
		}
	}
	if !data {
		return errors.New("the package is incomplete: the game data tables are missing")
	}
	version, _ := Installed(dir)
	if want != "" && version != want {
		return fmt.Errorf("the package is version %.12s, this launcher needs %.12s", version, want)
	}
	return nil
}

// Installed reports whether dir holds an offline package, and its version.
func Installed(dir string) (version string, ok bool) {
	if _, err := os.Stat(filepath.Join(dir, "offline-server.exe")); err != nil {
		return "", false
	}
	raw, err := os.ReadFile(filepath.Join(dir, "VERSION"))
	if err != nil || len(raw) > 200 {
		return "", true
	}
	return strings.TrimSpace(string(raw)), true
}

// swapDirs puts the unpacked folder in the place of dir. On Windows the first
// rename fails while a program in dir runs, and nothing has changed then.
func swapDirs(tmp, dir string, files []string) error {
	old := dir + ".old"
	clearPackage(old, files)
	had := false
	if _, err := os.Lstat(dir); err == nil {
		if err := os.Rename(dir, old); err != nil {
			return fmt.Errorf("the old package is in use (close the offline game): %w", err)
		}
		had = true
	}
	if err := os.Rename(tmp, dir); err != nil {
		if had {
			_ = os.Rename(old, dir)
		}
		return fmt.Errorf("put the new package in place: %w", err)
	}
	clearPackage(old, files)
	return nil
}

// Recover undoes a swap that was cut short between its two renames.
func Recover(dir string) {
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		_ = os.Rename(dir+".old", dir)
	}
}

type installed struct {
	Files []string `json:"files"`
}

func readMarker(dir string) ([]string, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, markerName))
	if err != nil {
		return nil, false
	}
	var m installed
	if json.Unmarshal(raw, &m) != nil {
		return nil, false
	}
	var files []string
	for _, f := range m.Files {
		if safeName(f) {
			files = append(files, f)
		}
	}
	return files, true
}

// removeFiles deletes the named files of dir and the folders that are empty
// afterwards, dir included.
func removeFiles(dir string, files []string) {
	dirs := map[string]bool{}
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f))
		_ = os.Remove(p)
		for d := filepath.Dir(p); len(d) > len(dir); d = filepath.Dir(d) {
			dirs[d] = true
		}
	}
	var deepest []string
	for d := range dirs {
		deepest = append(deepest, d)
	}
	sort.Slice(deepest, func(i, j int) bool { return len(deepest[i]) > len(deepest[j]) })
	for _, d := range append(deepest, dir) {
		_ = os.Remove(d) // only when empty
	}
}

// clearPackage removes a replaced package: what its marker lists, or, for one
// put there by hand, the files a package has. Anything else stays.
func clearPackage(dir string, newFiles []string) {
	if _, err := os.Lstat(dir); err != nil {
		return
	}
	files, ok := readMarker(dir)
	if !ok {
		files = append(append([]string{}, packageFiles...), newFiles...)
	}
	removeFiles(dir, append(files, markerName))
}

// ErrNotOurs: the package folder was not written by the launcher.
var ErrNotOurs = errors.New("the launcher did not install this folder")

// Uninstall deletes the files the launcher wrote into dir, and dir itself when
// nothing else is in it.
func Uninstall(dir string) error {
	files, ok := readMarker(dir)
	if !ok {
		if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return ErrNotOurs
	}
	removeFiles(dir, append(files, markerName))
	for _, f := range files {
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(f))); err == nil {
			return fmt.Errorf("some files in %s are in use; close the offline game and try again", dir)
		}
	}
	return nil
}

// Where the package may be: "offline" beside the launcher, or in the
// launcher's data folder when the launcher's folder cannot be written.

// Choose picks the package to play with: one of the wanted version if there is
// one, else the first there is.
func Choose(want string, dirs ...string) (dir, version string, ok bool) {
	for _, d := range dirs {
		v, have := Installed(d)
		if !have {
			continue
		}
		if !ok || (want != "" && v == want && version != want) {
			dir, version, ok = d, v, true
		}
	}
	return dir, version, ok
}

// Target is where a download goes: beside the launcher when its folder can be
// written and "offline" there is free or is a package, else in the data folder.
func Target(beside, inData string) string {
	if Writable(filepath.Dir(beside)) && checkTarget(beside) == nil {
		if _, err := os.Lstat(beside); err != nil || Writable(beside) {
			return beside
		}
	}
	return inData
}

// Writable reports whether a file can be made in dir.
func Writable(dir string) bool {
	f, err := os.CreateTemp(dir, ".offline-write-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}
