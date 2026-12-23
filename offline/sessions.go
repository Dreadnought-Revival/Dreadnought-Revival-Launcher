package offline

// The record of offline games on this PC. Two things need it: "Send offline
// logs" takes the last game's logs, and a crash report written during an
// offline game must never go to the server by itself, also when the launcher
// was closed or killed before the game ended.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

const (
	sessionsName = "sessions.json"
	sessionsKeep = 500 // far past what a week of crash reports can reach
)

// Session is one offline game, times in Unix seconds.
type Session struct {
	Start int64 `json:"start"`
	// End is 0 until the launcher saw the game end.
	End int64 `json:"end,omitempty"`
	// BrainLog is how long logs/mmogbrain.log was at the start: that file
	// grows over all games.
	BrainLog int64 `json:"brain_log_from,omitempty"`
}

// Sessions are the recorded offline games, oldest first.
func Sessions(dataDir string) []Session {
	var out []Session
	if raw, err := os.ReadFile(filepath.Join(dataDir, sessionsName)); err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func writeSessions(dataDir string, s []Session) error {
	if len(s) > sessionsKeep {
		s = s[len(s)-sessionsKeep:]
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dataDir, sessionsName)
	if err := os.WriteFile(path+".tmp", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// BeginSession records that an offline game starts.
func BeginSession(dataDir string, at time.Time) (Session, error) {
	s := Session{Start: at.Unix()}
	if info, err := os.Stat(filepath.Join(dataDir, "logs", "mmogbrain.log")); err == nil {
		s.BrainLog = info.Size()
	}
	return s, writeSessions(dataDir, append(Sessions(dataDir), s))
}

// EndSession records that the game which started at start has ended.
func EndSession(dataDir string, start int64, at time.Time) error {
	all := Sessions(dataDir)
	for i := range all {
		if all[i].Start == start && all[i].End == 0 {
			all[i].End = at.Unix()
		}
	}
	return writeSessions(dataDir, all)
}

// CloseOpenSessions ends every game the launcher did not see end. Called
// before an online game starts: what is written from then on is that game's.
func CloseOpenSessions(dataDir string, at time.Time) {
	all := Sessions(dataDir)
	open := false
	for i := range all {
		if all[i].End == 0 {
			all[i].End, open = at.Unix(), true
		}
	}
	if open {
		_ = writeSessions(dataDir, all)
	}
}

// Contains reports whether something written at t belongs to this game. A game
// not seen to end holds everything since its start.
func (s Session) Contains(t time.Time) bool {
	u := t.Unix()
	return u >= s.Start-2 && (s.End == 0 || u <= s.End+2)
}

// DuringOffline reports whether something written at t belongs to an offline
// game.
func DuringOffline(sessions []Session, t time.Time) bool {
	for _, s := range sessions {
		if s.Contains(t) {
			return true
		}
	}
	return false
}
