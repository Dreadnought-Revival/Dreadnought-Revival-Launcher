// Package offline is the launcher's side of offline mode that does not depend
// on Windows: the copy of the player's server save, the offline server
// program it starts, and the offline game's own settings folder.
//
// The save copy goes one way only, server to PC. Nothing here sends a save,
// or anything played offline, to the server.
package offline

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Notice is what the player is told wherever offline play is offered.
const Notice = "Offline progress is not saved to your account."

// The server's save copy (mmogbrain/savefile).
const (
	saveFormat = "dreadnought-revival-save"
	saveLimit  = 32 << 20
)

// ErrNoSave: the server has no copy to give, because the account has not
// played yet or the server is older than the copy.
var ErrNoSave = errors.New("the server has no save for this account yet")

// SaveFile is where the copy of the save from one server is kept. key names
// the server ("" = the default one).
func SaveFile(dataDir, key string) string {
	if key == "" {
		key = "default"
	}
	key = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '_' {
			return r
		}
		return '_'
	}, key)
	return filepath.Join(dataDir, "saves", key+".json")
}

type saveHeader struct {
	Format     string `json:"format"`
	Version    int    `json:"version"`
	ExportedAt string `json:"exported_at"`
}

func header(raw []byte) (saveHeader, error) {
	var h saveHeader
	if err := json.Unmarshal(raw, &h); err != nil || h.Format != saveFormat || h.Version < 1 {
		return h, errors.New("the server's answer is not a save copy")
	}
	return h, nil
}

// SaveDate is when the copy at path was made; false without a usable copy.
func SaveDate(path string) (time.Time, bool) {
	info, err := os.Stat(path)
	if err != nil || info.Size() > saveLimit {
		return time.Time{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}, false
	}
	h, err := header(raw)
	if err != nil {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339, h.ExportedAt)
	if err != nil {
		at = info.ModTime()
	}
	return at, true
}

// FetchSave downloads the signed-in player's save from url (mmogbrain's
// GET /launcher/save) and replaces the copy at path with it. Anything that is
// not a whole save copy leaves the old one.
func FetchSave(client *http.Client, url, token, path string) error {
	if token == "" {
		return errors.New("not signed in")
	}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return ErrNoSave
	default:
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, saveLimit+1))
	if err != nil {
		return err
	}
	if len(raw) > saveLimit {
		return fmt.Errorf("the save copy is larger than %d MB", saveLimit>>20)
	}
	if _, err := header(raw); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Offers reports whether the server has a copy to give this player: whether
// asking "keep a copy of your save?" makes sense. The answer's data is not
// kept: nothing is stored before the player says yes.
func Offers(client *http.Client, url, token string) bool {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil || token == "" {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, saveLimit+1))
	if err != nil || len(raw) > saveLimit {
		return false
	}
	_, err = header(raw)
	return err == nil
}
