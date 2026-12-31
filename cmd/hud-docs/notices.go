package main

import (
	_ "embed"
	"fmt"
	"io"
)

//go:embed LICENSE
var ownLicense string

//go:embed Go-LICENSE
var goLicense string

func writeNotices(w io.Writer) {
	fmt.Fprintf(w, "=== hud-docs (MIT) ===\n\n%s\n=== Go 1.26.6 standard library and runtime (BSD-3-Clause) ===\n\n%s", ownLicense, goLicense)
}
