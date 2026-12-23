//go:build windows

package main

// Offline mode: play with bots on this PC when the server cannot be reached.
// The offline package (a folder "offline" beside the launcher) holds a small
// copy of the server and the battle server's mod; the launcher starts it,
// trusts the certificate authority it made for this PC, starts the game
// against 127.0.0.1 and stops everything when the game closes. On Linux this
// same code runs inside the game's Wine or Proton prefix.
//
// The player's save is copied from the server to the PC when they turn that
// on, never the other way: offline progress is not saved to the account.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"github.com/Dreadnought-Revival/Dreadnought-Revival-Launcher/crashupload"
	"github.com/Dreadnought-Revival/Dreadnought-Revival-Launcher/offline"
)

// offlineSaveURL is mmogbrain's GET /launcher/save, through the gateway like
// every other launcher call.
var offlineSaveURL = "https://mmog.greybox.sixfoot.live/launcher/save"

// offlineCertName is what the settings' certificate list calls this PC's own
// certificate authority.
const offlineCertName = "Offline mode (this PC)"

const (
	offlineStartTimeout = 3 * time.Minute
	offlineStopTimeout  = 20 * time.Second
)

// offlineSession is one offline game, from the server's start to its stop.
type offlineSession struct {
	// done is closed when the game has closed and the server has stopped;
	// result (WaitGame's answer) is set before that.
	done   chan struct{}
	result map[string]any
}

func offlineDataDir() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "DreadnoughtPrivateServer", "offline")
}

// OfflineInfo is what the offline box and the settings show.
func (a *launcherAPI) OfflineInfo() map[string]any {
	a.mu.Lock()
	username, key := a.username, a.key
	if username == "" {
		username = a.saved.Username
	}
	a.mu.Unlock()
	settings := loadSettings()
	saveDate := ""
	if at, ok := offline.SaveDate(offline.SaveFile(offlineDataDir(), key)); ok {
		saveDate = at.Local().Format("2 January 2006 15:04")
	}
	_, err := os.Stat(filepath.Join(offlineDataDir(), "profiles", "local.json"))
	out := map[string]any{
		"saveDate": saveDate, "localProfile": err == nil,
		"newProfile": settings.OfflineNewProfile || saveDate == "", "sync": settings.OfflineSync,
		"name": username, "running": a.OfflineRunning(), "notice": offline.Notice,
		"hasProfile": offline.HasProfile(offlineDataDir()),
		"waiting":    len(offline.Outbox(offlineDataDir(), time.Now())),
	}
	a.addPackageInfo(out)
	return out
}

// syncSave copies the signed-in player's save from the server, when the
// setting is on. It only reads from the server.
func (a *launcherAPI) syncSave() {
	if !loadSettings().OfflineSync {
		return
	}
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	a.netMu.Lock()
	defer a.netMu.Unlock()
	a.mu.Lock()
	token, signedIn := a.token, a.username != ""
	a.mu.Unlock()
	if !signedIn {
		return
	}
	if token == "" || launcherTokenExpired(token) {
		var err error
		if token, _, err = a.renew(); err != nil {
			return
		}
	}
	client := launcherHTTPClient()
	client.Timeout = 20 * time.Second
	switch err := offline.FetchSave(client, offlineSaveURL, token, offline.SaveFile(offlineDataDir(), credentialServer)); {
	case err == nil:
		fmt.Println("[+] Offline mode: the copy of your save is up to date.")
	case errors.Is(err, offline.ErrNoSave):
		fmt.Printf("[*] Offline mode: %v.\n", err)
	default:
		fmt.Printf("[!] Offline mode: could not copy your save (%v); the copy you have is kept.\n", err)
	}
}

// NewOfflineProfile removes the offline profile kept on this PC, so the next
// offline game starts as a new player.
func (a *launcherAPI) NewOfflineProfile() map[string]any {
	fail := func(msg string) map[string]any { return map[string]any{"ok": false, "error": msg} }
	pkg, _, installed := a.offlinePackage()
	if !installed {
		return fail("Offline mode is not installed.")
	}
	if a.OfflineRunning() {
		return fail("Close the offline game first.")
	}
	cmd := exec.Command(filepath.Join(pkg, "offline-server.exe"), "new-profile", "-data", offlineDataDir())
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	if out, err := cmd.Output(); err != nil {
		return fail(fmt.Sprintf("Could not remove the offline profile: %v %s", err, out))
	}
	if err := updateSettings(func(s *launcherSettings) bool { s.OfflineNewProfile = true; return true }); err != nil {
		return fail("Could not save the setting: " + err.Error())
	}
	return map[string]any{"ok": true}
}

// OfflineRunning reports whether an offline game is starting or running.
func (a *launcherAPI) OfflineRunning() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return offlineRunningLocked(a.offline)
}

func offlineRunningLocked(s *offlineSession) bool {
	if s == nil {
		return false
	}
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

// PlayOffline starts the offline server and the game against it. name is the
// captain name of a new offline profile.
func (a *launcherAPI) PlayOffline(name string) map[string]any {
	fail := func(msg string) map[string]any { return map[string]any{"ok": false, "error": msg} }
	session := &offlineSession{done: make(chan struct{})}
	a.mu.Lock()
	if a.game != nil || a.starting || offlineRunningLocked(a.offline) {
		a.mu.Unlock()
		return fail("Dreadnought is already running.")
	}
	if a.swapping {
		a.mu.Unlock()
		return fail("Offline mode is being updated. Try again in a moment.")
	}
	a.offline = session
	cfg, key := a.cfg, a.key
	if name == "" {
		name = a.username
	}
	a.mu.Unlock()
	var record offline.Session // set once the start is written down
	endRecord := func() {
		if record.Start != 0 {
			if err := offline.EndSession(offlineDataDir(), record.Start, time.Now()); err != nil {
				fmt.Printf("[!] Offline mode: could not note the end of the game (%v)\n", err)
			}
		}
	}
	abandon := func(msg string) map[string]any {
		endRecord()
		session.result = map[string]any{"ok": false}
		close(session.done)
		return fail(msg)
	}

	pkg, _, installed := a.offlinePackage()
	if !installed {
		return abandon("Offline mode is not downloaded yet.")
	}
	gamePath := findGameBinary(a.exeDir, cfg)
	if gamePath == "" {
		// The page opens the settings: a player who never signed in has no
		// other way to them.
		r := abandon("Dreadnought was not found. Choose your game folder.")
		r["game"] = true
		return r
	}
	if mod := gwogModInfo(a.exeDir, cfg); len(mod) > 0 && !loadSettings().GwogKeep {
		a.mu.Lock()
		a.offline = nil
		a.mu.Unlock()
		close(session.done)
		return map[string]any{"ok": false, "gwogMod": mod, "error": "Incompatible mod detected."}
	}

	data := offlineDataDir()
	if err := os.MkdirAll(data, 0o700); err != nil {
		return abandon("Could not make the offline folder: " + err.Error())
	}
	args := []string{"run", "-data", data, "-package", pkg, "-game", gamePath}
	if save := offline.SaveFile(data, key); !loadSettings().OfflineNewProfile {
		if _, ok := offline.SaveDate(save); ok {
			args = append(args, "-save", save)
		}
	}
	if name != "" {
		args = append(args, "-name", name)
	}
	cmd := exec.Command(filepath.Join(pkg, "offline-server.exe"), args...)
	cmd.Dir = pkg
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	log, err := os.Create(filepath.Join(data, "offline-server.log"))
	if err != nil {
		return abandon("Could not write in the offline folder: " + err.Error())
	}
	cmd.Stderr = log
	// Written down before anything runs: a failed start is what "Send offline
	// logs" is for, and a crash report of this game must be known as one even
	// if the launcher does not live to see its end.
	if record, err = offline.BeginSession(data, time.Now()); err != nil {
		_ = log.Close()
		return abandon("Could not write in the offline folder: " + err.Error())
	}

	fmt.Println("[*] Offline mode: starting the server on this PC...")
	server, ready, err := offline.Start(cmd, offlineStartTimeout)
	if err != nil {
		_ = log.Close()
		return abandon("Offline mode could not start: " + err.Error())
	}
	stop := func() {
		server.Stop(offlineStopTimeout)
		_ = log.Close()
	}
	if err := trustOfflineCA(ready.CACert); err != nil {
		stop()
		return abandon(err.Error())
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		if err := offline.CopySettings(filepath.Join(local, "DreadGame")); err != nil {
			fmt.Printf("[!] Offline mode: could not copy your game settings (%v)\n", err)
		}
	}

	// The game against this PC: no server name to look up.
	cfg.Server = ""
	cfg.GatewayIP, cfg.GatewayPort = ready.GatewayHost, ready.GatewayPort
	cfg.FirmamentHost, cfg.FirmamentPort = ready.FirmamentHost, ready.FirmamentPort
	cfg.offlineClockURL = ready.HTTP + "/launcher/clock"
	afterGwog, err := gwogBeforeStart(a.exeDir, cfg)
	if err != nil {
		stop()
		return abandon("Could not turn gwog's patch off for this game (" + err.Error() + "). Close Dreadnought and try again.")
	}
	started := time.Now()
	game, err := startGame(a.exeDir, cfg, ready.Token, ready.Username)
	if err != nil {
		afterGwog(0)
		stop()
		return abandon(capitalise(err.Error()))
	}
	go afterGwog(game.Pid)
	go func() {
		result := a.waitFor(game, started, true)
		select {
		case <-server.Done():
			result["serverStopped"] = true
		default:
		}
		stop()
		// The crash reports of an offline game are the player's own: nothing
		// of it goes to the server, also not with the next online game.
		if result["crashed"] == true || result["exitCrash"] == true {
			time.Sleep(crashSettle)
		}
		for _, r := range crashupload.Find(a.crashRoots(), started) {
			markCrashSent(r.Name)
		}
		endRecord()
		fmt.Println("[*] Offline mode: stopped.")
		session.result = result
		close(session.done)
	}()
	return map[string]any{"ok": true, "username": ready.Username, "saveDate": ready.SaveDate, "notice": offline.Notice}
}

// trustOfflineCA adds the certificate authority the offline server made for
// this PC to the player's trusted roots, as the server's certificate is
// (Windows asks once). The settings list it and can remove it, and it goes
// after 30 days without use like the others.
func trustOfflineCA(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("Could not read the offline certificate: %w", err)
	}
	der, err := parseCACert(raw)
	if err != nil {
		return fmt.Errorf("The offline certificate is damaged: %w", err)
	}
	if !caTrusted(der) {
		if err := installCA(der); err != nil || !caTrusted(der) {
			return errors.New("The offline certificate was not installed. Windows asks you to confirm it -- choose Yes to continue.")
		}
	}
	noteCertUsed(der, offlineCertName)
	return nil
}
