package offline

import (
	"errors"
	"os"
	"path/filepath"
)

// SavedSuffix gives the offline game its own Saved folder (Saved_Offline), so
// that playing offline leaves what the game keeps for the online account
// alone, and its log is never taken for an online one. The switch is the
// engine's -saveddirsuffix=.
const SavedSuffix = "Offline"

// The player's own settings, taken over once so the offline game looks and
// handles as the online one does.
var playerSettings = []string{"GameUserSettings.ini", "Input.ini", "Engine.ini", "Scalability.ini"}

// CopySettings copies the player's game settings from Saved to Saved_Offline
// under gameData (%LOCALAPPDATA%\DreadGame), keeping what is there already.
func CopySettings(gameData string) error {
	from := filepath.Join(gameData, "Saved", "Config", "WindowsNoEditor")
	to := filepath.Join(gameData, "Saved_"+SavedSuffix, "Config", "WindowsNoEditor")
	for _, name := range playerSettings {
		if _, err := os.Stat(filepath.Join(to, name)); err == nil {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(from, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := os.MkdirAll(to, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(to, name), raw, 0o600); err != nil {
			return err
		}
	}
	return nil
}
