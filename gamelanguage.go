package main

import "strings"

// The game's own languages: the folders of
// DreadGame/Content/Localization/DreadGame (de, en, es, fr, pl, ru, zh-cn).
//
// The choice goes where the original Grey Box launcher put it, the game's
// registry value (gamelanguage_windows.go), which the game reads at start
// and which wins over everything else; and as -culture=<code> on Play, the
// option UE4's culture setup (0xC2B520) takes before its configuration and
// the Windows language. "Automatic" removes the registry value and passes
// no option. Verified on a test host 2026-12-13: -culture=de and
// -culture=zh-CN were taken ("Overriding culture ... w/ command-line
// option", no "falling back to 'en'"), and a registry value overrode them.
var gameLanguages = []struct {
	Code string `json:"code"`
	Name string `json:"name"`
}{
	{"en", "English"},
	{"de", "Deutsch"},
	{"fr", "Français"},
	{"es", "Español"},
	{"pl", "Polski"},
	{"ru", "Русский"},
	{"zh-CN", "简体中文"},
}

// validGameLanguage reports whether code is one of the game's languages, or
// "" (automatic).
func validGameLanguage(code string) bool {
	if code == "" {
		return true
	}
	for _, l := range gameLanguages {
		if l.Code == code {
			return true
		}
	}
	return false
}

// gameLanguageArgs is the start option for the chosen language (none for
// automatic or an unknown value, e.g. a hand-edited settings file).
func gameLanguageArgs(code string) []string {
	code = strings.TrimSpace(code)
	if code == "" || !validGameLanguage(code) {
		return nil
	}
	return []string{"-culture=" + code}
}
