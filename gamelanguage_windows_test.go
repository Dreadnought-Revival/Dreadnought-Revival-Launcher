package main

import "testing"

// The language goes into the game's own registry value, and "automatic"
// removes it. (Runs against the current user's registry: on a test machine
// or a scratch Wine prefix.)
func TestSetGameCulture(t *testing.T) {
	before := gameCulture()
	t.Cleanup(func() { _ = setGameCulture(before) })
	if err := setGameCulture("de"); err != nil {
		t.Fatal(err)
	}
	if got := gameCulture(); got != "de" {
		t.Fatalf("Culture = %q, want de", got)
	}
	if err := setGameCulture(""); err != nil {
		t.Fatal(err)
	}
	if got := gameCulture(); got != "" {
		t.Errorf("after automatic: Culture = %q, want none", got)
	}
	if err := setGameCulture(""); err != nil {
		t.Errorf("removing a value that is not there: %v", err)
	}
}
