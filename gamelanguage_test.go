package main

import "testing"

func TestGameLanguageArgs(t *testing.T) {
	for code, want := range map[string]string{"": "", "de": "-culture=de", "zh-CN": "-culture=zh-CN", "xx": "", "de -nosteam": ""} {
		got := gameLanguageArgs(code)
		if want == "" && len(got) != 0 || want != "" && (len(got) != 1 || got[0] != want) {
			t.Errorf("%q: %v, want %q", code, got, want)
		}
	}
	if !validGameLanguage("") || !validGameLanguage("ru") || validGameLanguage("EN") {
		t.Error("validGameLanguage: automatic and listed codes only, as listed")
	}
}
