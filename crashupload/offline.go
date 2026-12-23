package crashupload

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
)

// offlineSwitch is on the command line of every game offline mode starts
// (-saveddirsuffix=Offline, the battle server's OfflineHost).
const offlineSwitch = "saveddirsuffix=offline"

// FromOfflineGame reports whether a report names the offline switch in one of
// its small files (the dump is not read). A second line of defence beside the
// launcher's own record of offline games.
//
// GUESS: that this build writes the command line into the report
// (CrashContext.runtime-xml does in later UE4); a report without it is told by
// its time alone.
func FromOfflineGame(r Report) bool {
	entries, err := os.ReadDir(r.Dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 || strings.EqualFold(filepath.Ext(e.Name()), ".dmp") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(r.Dir, e.Name()))
		if err != nil {
			continue
		}
		// UTF-16 text reads as the same letters with zeros between.
		data = bytes.ReplaceAll(data, []byte{0}, nil)
		if bytes.Contains(bytes.ToLower(data), []byte(offlineSwitch)) {
			return true
		}
	}
	return false
}
