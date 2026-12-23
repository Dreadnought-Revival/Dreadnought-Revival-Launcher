//go:build windows

package main

// The page's heading font, Teko (SIL Open Font License, fonts/Teko-OFL.txt;
// also in the font file's own name table), cut to Latin and Latin Extended.
// It travels inside the exe and the page: no request is made for it, and
// Linux, which has neither Teko nor Windows' Bahnschrift, shows the same page.

import (
	_ "embed"
	"encoding/base64"
	"strings"
)

//go:embed fonts/teko.woff2
var tekoFont []byte

// withFont puts the font into the page's style.
func withFont(page string) string {
	face := "@font-face { font-family:'Teko'; font-style:normal; font-weight:300 700; " +
		"src:url(data:font/woff2;base64," + base64.StdEncoding.EncodeToString(tekoFont) + ") format('woff2'); }"
	return strings.Replace(page, "/*@font-face*/", face, 1)
}
