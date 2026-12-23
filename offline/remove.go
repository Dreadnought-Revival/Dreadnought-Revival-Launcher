package offline

// Removing what offline mode made in its data folder. The battle server's
// folder in there holds links into the player's game (cmd/offline-server,
// mirror.go), so it is taken apart one entry at a time and never followed: a
// recursive delete through a link would delete the game.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// RemoveData deletes the offline data: certificates, logs, unsent logs and the
// battle server's folder; with profile also the offline profile and the copy
// of the save. It returns what it had to leave.
func RemoveData(dataDir string, profile bool) (left []string) {
	left = removeMirror(filepath.Join(dataDir, "host"))
	for _, f := range []string{"ca.crt", "server.crt", "server.key", "firmament.crt", "firmament.key"} {
		_ = os.Remove(filepath.Join(dataDir, "certs", f))
	}
	_ = os.Remove(filepath.Join(dataDir, "certs"))
	own := []string{"logs", "outbox"}
	if profile {
		own = append(own, "profiles", "saves")
	}
	for _, d := range own {
		// Folders of files only, written by the launcher and its server.
		p := filepath.Join(dataDir, d)
		if info, err := os.Lstat(p); err != nil || !info.IsDir() {
			_ = os.Remove(p)
			continue
		}
		if err := os.RemoveAll(p); err != nil {
			left = append(left, p)
		}
	}
	for _, f := range []string{"offline-server.log", "lock", sessionsName} {
		if err := os.Remove(filepath.Join(dataDir, f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			left = append(left, filepath.Join(dataDir, f))
		}
	}
	_ = os.Remove(dataDir) // when nothing is left in it
	return left
}

// HasProfile reports whether there is an offline profile or a copy of a save
// to lose.
func HasProfile(dataDir string) bool {
	for _, d := range []string{"profiles", "saves"} {
		if entries, err := os.ReadDir(filepath.Join(dataDir, d)); err == nil && len(entries) > 0 {
			return true
		}
	}
	return false
}

// removeMirror takes the battle server's folder apart. Only its own four
// folders (the root, DreadGame, Binaries, Win64) are opened; everything else
// in them is removed as one entry, which takes a link away without looking
// behind it and leaves a folder with something in it.
func removeMirror(host string) (left []string) {
	levels := []string{}
	dir := host
	for _, next := range []string{"DreadGame", "Binaries", "Win64", ""} {
		info, err := os.Lstat(dir)
		if err != nil {
			break
		}
		if !info.IsDir() || info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			_ = os.Remove(dir) // a link where a folder of our own should be
			break
		}
		if _, err := os.Readlink(dir); err == nil {
			_ = os.Remove(dir)
			break
		}
		levels = append(levels, dir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			break
		}
		found := ""
		for _, e := range entries {
			if next != "" && strings.EqualFold(e.Name(), next) {
				found = filepath.Join(dir, e.Name())
			}
		}
		if found == "" {
			break
		}
		dir = found
	}
	for i := len(levels) - 1; i >= 0; i-- {
		entries, _ := os.ReadDir(levels[i])
		for _, e := range entries {
			p := filepath.Join(levels[i], e.Name())
			if i+1 < len(levels) && p == levels[i+1] {
				continue // done already, or left with something in it
			}
			if err := os.Remove(p); err != nil {
				left = append(left, p)
			}
		}
		if err := os.Remove(levels[i]); err != nil && !errors.Is(err, fs.ErrNotExist) && len(left) == 0 {
			left = append(left, levels[i])
		}
	}
	return left
}
