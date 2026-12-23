//go:build windows

package main

// The two things offline mode says to the server, both only after the player
// agreed: asking for the save copy (a download), and "Send offline logs".

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"github.com/Dreadnought-Revival/Dreadnought-Revival-Launcher/crashupload"
	"github.com/Dreadnought-Revival/Dreadnought-Revival-Launcher/logupload"
	"github.com/Dreadnought-Revival/Dreadnought-Revival-Launcher/offline"
)

// offlineLogsMaxRaw is the most text of one offline game that is sent.
const offlineLogsMaxRaw = 64 << 20

// afterSignIn runs after a sign-in with the server.
func (a *launcherAPI) afterSignIn() {
	a.syncSave()
	a.flushOfflineLogs()
}

// sessionToken is a valid token for the server, signing in again if needed.
func (a *launcherAPI) sessionToken() (string, error) {
	a.mu.Lock()
	token, signedIn := a.token, a.username != ""
	a.mu.Unlock()
	if !signedIn {
		return "", errors.New("not signed in")
	}
	if token == "" || launcherTokenExpired(token) {
		var err error
		if token, _, err = a.renew(); err != nil {
			return "", err
		}
	}
	return token, nil
}

// SaveQuestion reports whether to ask, once, "keep a copy of your save?": the
// player is signed in, was not asked, and the server has a copy to give. A
// server without the save copy is silently asked again another time.
func (a *launcherAPI) SaveQuestion() map[string]any {
	no := map[string]any{"ask": false}
	if s := loadSettings(); s.OfflineAsked || s.OfflineSync {
		return no
	}
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	a.netMu.Lock()
	defer a.netMu.Unlock()
	token, err := a.sessionToken()
	if err != nil {
		return no
	}
	client := launcherHTTPClient()
	client.Timeout = 10 * time.Second
	return map[string]any{"ask": offline.Offers(client, offlineSaveURL, token)}
}

// AnswerSaveQuestion records the answer; the settings can change it later.
func (a *launcherAPI) AnswerSaveQuestion(yes bool) bool {
	return a.SetOption("offlineSync", yes)
}

// offlineAccount names the account offline logs wait for: the player of the
// server in use, signed in now or remembered. "" without one.
func (a *launcherAPI) offlineAccount() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	name := a.username
	if name == "" {
		name = a.saved.Username
	}
	if name == "" {
		return ""
	}
	return a.key + "/" + strings.ToLower(name)
}

// offlineSaved is the offline game's own Saved folder.
func offlineSaved() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "DreadGame", "Saved_"+offline.SavedSuffix)
}

// offlineCrashReports are the crash reports of the game s.
func (a *launcherAPI) offlineCrashReports(s offline.Session) []crashupload.Report {
	roots := append(a.crashRoots(),
		crashupload.Root{Dir: filepath.Join(offlineSaved(), "Crashes")},
		crashupload.Root{Dir: filepath.Join(offlineSaved(), "Logs"),
			Match: func(n string) bool { return strings.HasPrefix(strings.ToUpper(n), "UE4CC") }})
	var out []crashupload.Report
	for _, r := range crashupload.Find(roots, time.Unix(s.Start-2, 0)) {
		if s.Contains(r.Modified) && len(out) < crashPerSession {
			out = append(out, r)
		}
	}
	return out
}

// markOfflineCrashes notes every crash report of an offline game as dealt
// with, so that it never goes by itself.
func (a *launcherAPI) markOfflineCrashes() {
	for _, s := range offline.Sessions(offlineDataDir()) {
		for _, r := range a.offlineCrashReports(s) {
			markCrashSent(r.Name)
		}
	}
}

// SendOfflineLogs prepares the last offline game's logs and sends them, or
// keeps them for the next online sign-in.
func (a *launcherAPI) SendOfflineLogs() map[string]any {
	fail := func(msg string) map[string]any { return map[string]any{"ok": false, "message": msg} }
	if a.OfflineRunning() {
		return fail("Close the offline game first.")
	}
	account := a.offlineAccount()
	if account == "" {
		return fail("Sending needs your account. Sign in once while the server can be reached, then press this again.")
	}
	data := offlineDataDir()
	games := offline.Sessions(data)
	if len(games) == 0 {
		return fail("There is no offline game to send yet.")
	}
	if err := a.queueOfflineLogs(account, games[len(games)-1]); err != nil {
		fmt.Printf("[!] Offline logs: %v\n", err)
		return fail("The logs could not be prepared: " + err.Error())
	}
	sent, err := a.flushOfflineLogs()
	var refused *logupload.RefusedError
	switch {
	case errors.As(err, &refused):
		return fail("The server refused the offline logs (too large or damaged); they were discarded.")
	case errors.Is(err, logupload.ErrNotSupported):
		return fail("The server does not take offline logs yet. They are kept on this PC and sent at a later sign-in.")
	case sent > 0 && err == nil:
		return map[string]any{"ok": true, "message": "Your offline logs were sent. Thank you."}
	}
	return map[string]any{"ok": true, "queued": true,
		"message": "The server cannot be reached. Your offline logs are kept on this PC and sent at your next online sign-in."}
}

// queueOfflineLogs writes the game's logs and crash reports, redacted, into
// the outbox.
func (a *launcherAPI) queueOfflineLogs(account string, game offline.Session) (err error) {
	data := offlineDataDir()
	dir, err := offline.NewQueued(data)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	q := &offline.Queued{Dir: dir, Account: account, Created: time.Now().Unix(), Version: launcherVersion, Session: game.Start}
	if game.End > game.Start {
		q.Seconds = game.End - game.Start
	}

	_, pkgVersion, _ := a.offlinePackage()
	stamp := func(u int64) string {
		if u == 0 {
			return "not seen (the launcher was closed)"
		}
		return time.Unix(u, 0).UTC().Format(time.RFC3339)
	}
	header := []string{
		"Dreadnought Revival: logs of an offline game, sent by the player",
		"launcher " + launcherVersion + ", offline package " + pkgVersion,
		"started " + stamp(game.Start) + ", ended " + stamp(game.End),
		fmt.Sprintf("system: %s, under Wine or Proton: %v", runtime.GOARCH, underWine()),
	}
	red := logupload.NewRedactor(os.Getenv("COMPUTERNAME"), os.Getenv("USERPROFILE"))
	bundle := filepath.Join(dir, "bundle.log")
	if _, err = offline.Bundle(bundle, header, offline.SessionLogs(data, filepath.Join(offlineSaved(), "Logs"), game), red); err != nil {
		return err
	}
	parts := filepath.Join(dir, "log")
	if err = os.Mkdir(parts, 0o700); err != nil {
		return err
	}
	m, err := logupload.Spool(bundle, parts, nil, logupload.Options{MaxRaw: offlineLogsMaxRaw})
	if err != nil {
		return err
	}
	_ = os.Remove(bundle)
	if q.Log, err = offline.Parts(dir, m); err != nil {
		return err
	}

	a.mu.Lock()
	token := a.token
	a.mu.Unlock()
	for i, r := range a.offlineCrashReports(game) {
		sub := filepath.Join(dir, fmt.Sprintf("crash-%d", i))
		if err := os.MkdirAll(filepath.Join(sub, "parts"), 0o700); err != nil {
			return err
		}
		zipped := filepath.Join(sub, "report.zip")
		if _, perr := crashupload.Pack(r, zipped, crashNeedles(token)); perr != nil {
			fmt.Printf("[!] Offline logs: crash report %s left out: %v\n", r.Name, perr)
			continue
		}
		cm, cerr := crashupload.Split(zipped, filepath.Join(sub, "parts"))
		_ = os.Remove(zipped)
		if cerr != nil {
			continue
		}
		cp, cerr := offline.Parts(dir, cm)
		if cerr != nil {
			return cerr
		}
		q.Crashes = append(q.Crashes, offline.QueuedCrash{Report: crashupload.ReportName(r.Name), Modified: r.Modified.Unix(), Parts: cp})
		markCrashSent(r.Name)
	}
	return q.Save(data)
}

// flushOfflineLogs sends what waits for the signed-in account. It returns how
// many presses of the button went through, and why the last one did not.
func (a *launcherAPI) flushOfflineLogs() (sent int, err error) {
	a.sendMu.Lock()
	defer a.sendMu.Unlock()
	data := offlineDataDir()
	account := a.offlineAccount()
	var mine []*offline.Queued
	for _, q := range offline.Outbox(data, time.Now()) {
		if account != "" && q.For(account) {
			mine = append(mine, q)
		}
	}
	if len(mine) == 0 {
		return 0, nil
	}
	token, err := a.sessionToken()
	if err != nil {
		return 0, err
	}
	client := launcherHTTPClient()
	client.Timeout = 90 * time.Second // per request: a part is a few MB at most
	to := offline.Uploads{Client: client, Token: token, LogURL: logUploadURL, CrashURL: crashUploadURL, Attempts: 2}
	for _, q := range mine {
		if serr := q.Send(data, to); serr != nil {
			fmt.Printf("[!] Offline logs not sent: %v\n", serr)
			err = serr
			var refused *logupload.RefusedError
			if !errors.As(serr, &refused) {
				break // the server is away: the rest would fail too
			}
			continue
		}
		sent++
		fmt.Println("[+] Offline logs sent.")
	}
	return sent, err
}

// underWine: the launcher runs under Wine or Proton (ntdll tells).
func underWine() bool {
	return windows.NewLazySystemDLL("ntdll.dll").NewProc("wine_get_version").Find() == nil
}
