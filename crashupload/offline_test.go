package crashupload

import (
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

func TestFromOfflineGame(t *testing.T) {
	report := func(name string, data []byte) Report {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
		return Report{Dir: dir, Name: "r"}
	}
	wide := func(s string) []byte {
		var b []byte
		for _, u := range utf16.Encode([]rune(s)) {
			b = append(b, byte(u), byte(u>>8))
		}
		return b
	}
	for _, c := range []struct {
		name string
		data []byte
		want bool
	}{
		{"CrashContext.runtime-xml", []byte("<CommandLine>-noeac -saveddirsuffix=Offline</CommandLine>"), true},
		{"Report.wer", wide("AppPath x -SavedDirSuffix=OfflineHost"), true},
		{"CrashContext.runtime-xml", []byte("<CommandLine>-noeac</CommandLine>"), false},
		{"UE4Minidump.dmp", []byte("-saveddirsuffix=Offline"), false}, // not read
	} {
		if got := FromOfflineGame(report(c.name, c.data)); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
