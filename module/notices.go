//go:build wasip1

package main

// notices.go — the licence texts travel inside mod.wasm, because a mod's package holds mod.json and mod.wasm only.
// Each is a byte copy: this repository's LICENSE, then the texts for the library code that the build links into the
// module (notices/SOURCES.md). The export is what keeps the texts in the module.
//
// LICENSE here is a copy of the repository's own root LICENSE: go:embed never reaches a parent directory, and this
// module builds from its own folder, one level under the repository root.

import (
	_ "embed"
	"unsafe"
)

//go:embed LICENSE
var ownLicence string

//go:embed notices/TinyGo-LICENSE
var tinygoLicence string

//go:embed notices/Go-LICENSE
var goLicence string

//go:embed notices/wasi-libc-LICENSE
var wasiLicence string

//go:embed notices/wasi-libc-LICENSE-MIT
var wasiMIT string

//go:embed notices/musl-COPYRIGHT
var muslCopyright string

//go:embed notices/cloudlibc-LICENSE
var cloudlibcLicence string

// notice_text answers the nth text as (pointer << 32 | length), or 0 past the last.
//
//go:wasmexport notice_text
func noticeText(n uint32) uint64 {
	all := [...]string{ownLicence, tinygoLicence, goLicence, wasiLicence, wasiMIT, muslCopyright, cloudlibcLicence}
	if n >= uint32(len(all)) {
		return 0
	}
	return uint64(uintptr(unsafe.Pointer(unsafe.StringData(all[n]))))<<32 | uint64(len(all[n]))
}
