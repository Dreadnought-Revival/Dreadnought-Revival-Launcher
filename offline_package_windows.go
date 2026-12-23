//go:build windows

package main

// The offline package on this PC: where it is, downloading it when the player
// asks (package offline does the work), and removing it. It comes from the
// launcher's GitHub releases, so this works while our server is down.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/windows"

	"github.com/Dreadnought-Revival/Dreadnought-Revival-Launcher/offline"
)

// releaseByTagURL is GitHub's API for the release of one launcher version.
var releaseByTagURL = "https://api.github.com/repos/Dreadnought-Revival/Dreadnought-Revival-Launcher/releases/tags/v"

// testReleaseFolder beside a local build's exe stands in for a release, so the
// download can be tried before there is one. Released launchers ignore it.
const testReleaseFolder = "offline-release"

// packageDownload is the state of the one download at a time.
type packageDownload struct {
	mu          sync.Mutex
	active      bool
	cancel      context.CancelFunc
	done, total int64
	size        int64 // of the release's package, once asked
	err         string
}

// offlinePackageDirs are the two places the package may be: "offline" beside
// the launcher, or in the launcher's data folder when that cannot be written.
func offlinePackageDirs(exeDir string) (beside, inData string) {
	return filepath.Join(exeDir, "offline"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "DreadnoughtPrivateServer", "offline-package")
}

// offlinePackage is the package to play with.
func (a *launcherAPI) offlinePackage() (dir, version string, ok bool) {
	beside, inData := offlinePackageDirs(a.exeDir)
	offline.Recover(beside)
	offline.Recover(inData)
	return offline.Choose(offlinePackageRef, beside, inData)
}

func (a *launcherAPI) addPackageInfo(out map[string]any) {
	_, version, installed := a.offlinePackage()
	out["installed"] = installed
	// Another version than this launcher's: an update is offered, and the old
	// one still plays.
	out["outdated"] = installed && offlinePackageRef != "" && version != offlinePackageRef
	for k, v := range a.OfflineProgress() {
		out[k] = v
	}
}

// offlineRelease is the release this launcher's package comes from, and the
// client that reads it.
func (a *launcherAPI) offlineRelease(ctx context.Context) (offline.Release, *http.Client, error) {
	if _, ok := parseVersion(launcherVersion); ok {
		client := updateHTTPClient(0) // the context and the stall timer end it
		rel, err := offline.FetchRelease(ctx, client, releaseByTagURL+launcherVersion, "Dreadnought-Revival-launcher/"+launcherVersion)
		return rel, client, err
	}
	folder := filepath.Join(a.exeDir, testReleaseFolder)
	info, err := os.Stat(filepath.Join(folder, offline.AssetName))
	if err != nil {
		return offline.Release{}, nil, errors.New("this is a test build: there is no release to download from")
	}
	rel := offline.Release{Tag: "test", Assets: []offline.Asset{
		{Name: offline.AssetName, URL: "file:///" + offline.AssetName, Size: info.Size()},
		{Name: "SHA256SUMS.txt", URL: "file:///SHA256SUMS.txt"}}}
	return rel, &http.Client{Transport: http.NewFileTransport(http.Dir(folder))}, nil
}

// OfflineCheck asks how large the download is.
func (a *launcherAPI) OfflineCheck() map[string]any {
	rel, _, err := a.offlineRelease(context.Background())
	if err == nil {
		if asset, ok := rel.Asset(offline.AssetName); ok {
			a.download.mu.Lock()
			a.download.size = asset.Size
			a.download.mu.Unlock()
			return map[string]any{"ok": true, "sizeBytes": asset.Size}
		}
		err = offline.ErrNoPackage
	}
	return map[string]any{"ok": false, "error": downloadError(err)}
}

// downloadError is what the player reads; the console has the details.
func downloadError(err error) string {
	fmt.Printf("[!] Offline mode: %v\n", err)
	if errors.Is(err, offline.ErrUnreachable) {
		return "GitHub cannot be reached. Check your internet connection and try again."
	}
	return capitalise(err.Error())
}

// OfflineProgress is what the page shows while downloading.
func (a *launcherAPI) OfflineProgress() map[string]any {
	a.download.mu.Lock()
	defer a.download.mu.Unlock()
	return map[string]any{"downloading": a.download.active, "done": a.download.done, "total": a.download.total,
		"sizeBytes": a.download.size, "downloadError": a.download.err}
}

// OfflineDownload starts downloading the package; the page asks
// OfflineProgress how far it is.
func (a *launcherAPI) OfflineDownload() map[string]any {
	d := &a.download
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.active {
		return map[string]any{"ok": true}
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.active, d.cancel, d.done, d.total, d.err = true, cancel, 0, 0, ""
	go func() {
		err := a.downloadPackage(ctx)
		cancel()
		d.mu.Lock()
		defer d.mu.Unlock()
		d.active = false
		switch {
		case err == nil:
			fmt.Println("[+] Offline mode: downloaded.")
		case errors.Is(err, context.Canceled):
			d.err = "Download cancelled."
		default:
			d.err = downloadError(err)
		}
	}()
	return map[string]any{"ok": true}
}

// OfflineCancel stops a download.
func (a *launcherAPI) OfflineCancel() {
	a.download.mu.Lock()
	defer a.download.mu.Unlock()
	if a.download.cancel != nil {
		a.download.cancel()
	}
}

func (a *launcherAPI) downloadPackage(ctx context.Context) error {
	rel, client, err := a.offlineRelease(ctx)
	if err != nil {
		return err
	}
	beside, inData := offlinePackageDirs(a.exeDir)
	in := offline.Installer{
		Client: client, Agent: "Dreadnought-Revival-launcher/" + launcherVersion,
		Dir: offline.Target(beside, inData), Want: offlinePackageRef,
		Progress: func(done, total int64) {
			a.download.mu.Lock()
			a.download.done, a.download.total = done, total
			a.download.mu.Unlock()
		},
		Swap: a.swapPackage,
	}
	return in.Install(ctx, rel)
}

// swapPackage runs swap while no offline server uses a package.
func (a *launcherAPI) swapPackage(swap func() error) error {
	a.mu.Lock()
	if offlineRunningLocked(a.offline) || offlineServerRunning(offlineDataDir()) {
		a.mu.Unlock()
		return errors.New("an offline game is running: close it and download again")
	}
	a.swapping = true
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.swapping = false
		a.mu.Unlock()
	}()
	return swap()
}

// offlineServerRunning: the offline server holds its data folder's lock file
// without sharing while it runs (cmd/offline-server), also one another
// launcher started.
func offlineServerRunning(dataDir string) bool {
	name, err := windows.UTF16PtrFromString(filepath.Join(dataDir, "lock"))
	if err != nil {
		return false
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return errors.Is(err, windows.ERROR_SHARING_VIOLATION)
	}
	_ = windows.CloseHandle(h)
	return false
}

// OfflineRemove removes offline mode: the downloaded package, this PC's own
// certificate and what the offline server made. The offline profile and the
// save copy go only when the player says so.
func (a *launcherAPI) OfflineRemove(deleteProfile bool) map[string]any {
	fail := func(msg string) map[string]any { return map[string]any{"ok": false, "error": msg} }
	a.download.mu.Lock()
	downloading := a.download.active
	a.download.mu.Unlock()
	data := offlineDataDir()
	if downloading {
		return fail("Cancel the download first.")
	}
	if a.OfflineRunning() || offlineServerRunning(data) {
		return fail("Close the offline game first.")
	}
	// The record of offline games goes with the data: their crash reports are
	// marked first, so that none of them is sent later.
	a.markOfflineCrashes()

	hashes := map[string]bool{}
	for _, r := range loadSettings().Certs {
		if r.Name == offlineCertName || r.Server == offlineCertName {
			hashes[r.SHA256] = true
		}
	}
	if raw, err := os.ReadFile(filepath.Join(data, "certs", "ca.crt")); err == nil {
		if der, err := parseCACert(raw); err == nil {
			hashes[certHash(der)] = true
		}
	}
	for hash := range hashes {
		if _, err := removeCert(hash); err != nil {
			return fail("The offline certificate was not removed. Windows asks you to confirm -- choose Yes.")
		}
	}

	note := "Offline mode was removed."
	beside, inData := offlinePackageDirs(a.exeDir)
	for _, dir := range []string{beside, inData, beside + ".old", inData + ".old"} {
		err := offline.Uninstall(dir)
		switch {
		case errors.Is(err, offline.ErrNotOurs):
			if _, ok := offline.Installed(dir); ok {
				note += " The folder " + dir + " was not downloaded by this launcher: delete it yourself."
			}
		case err != nil:
			return fail(capitalise(err.Error()))
		}
	}
	if left := offline.RemoveData(data, deleteProfile); len(left) > 0 {
		fmt.Printf("[!] Offline mode: left in place: %v\n", left)
		note += " Some files could not be deleted; they are in " + data + "."
	}
	// Else the save copy would come back at the next sign-in.
	_ = updateSettings(func(s *launcherSettings) bool {
		s.OfflineSync, s.OfflineNewProfile = false, false
		return true
	})
	if !deleteProfile && offline.HasProfile(data) {
		note += " Your offline profile and save copy are kept."
	}
	return map[string]any{"ok": true, "message": note}
}
