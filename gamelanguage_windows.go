package main

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

// The game's own language setting, the one the original Grey Box launcher
// wrote: HKCU\SOFTWARE\Grey Box\Dreadnought, value Culture (the game's
// "DnPlayer" strings: "Grey Box", "Dreadnought", "Culture", "AuthToken",
// "SOFTWARE\%s\%s"). At start the game reads it (0x5446A0) and it WINS over
// -culture: a test host with Culture=fr and -culture=de logged "Overriding
// culture de w/ command-line option", then "Overrode culture with value of
// fr" (2026-12-13). With no value it logs "Could not override culture from
// registry, using current culture" and the start option stays.
const gameCultureKey = `SOFTWARE\Grey Box\Dreadnought`

// setGameCulture writes the game's language; "" removes the value, so the
// game's own choice (its configuration, else the Windows language) applies.
func setGameCulture(code string) error {
	if code == "" {
		k, err := registry.OpenKey(registry.CURRENT_USER, gameCultureKey, registry.SET_VALUE)
		if err != nil {
			return nil // no key, so no value either
		}
		defer func() { _ = k.Close() }()
		if err := k.DeleteValue("Culture"); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, gameCultureKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer func() { _ = k.Close() }()
	return k.SetStringValue("Culture", code)
}

// gameCulture reads the value back ("" if none).
func gameCulture() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, gameCultureKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer func() { _ = k.Close() }()
	v, _, err := k.GetStringValue("Culture")
	if err != nil {
		return ""
	}
	return v
}
