# Where each notice comes from

Each file is a byte copy of the file at the address. `ui/mod.wasm` holds every one of them (`module/notices.go`).
The six rows below are byte copies of `tensorwire/mod-ccl`'s own `module/notices/` (same TinyGo pin, 0.43.0).
`module/LICENSE` is a copy of this repository's own root `LICENSE`, made only because `go:embed` cannot reach a
parent directory.

`tool.wasm` in the companion `hud-docs` tool package uses the same TinyGo 0.43.0 pin. The three native `hud-docs`
binaries (`darwin/arm64`, `linux/amd64`, `windows/amd64`) link the Go 1.26.6 standard library and runtime only
(no `wazero`, no `golang.org/x/sys` — `wazero` is test-only in `module/module_test.go`). `hud-docs -notices` prints
the MIT licence and `Go-LICENSE` verbatim.

| File | Repository (github.com) | Path | Tag and commit | SHA-256 |
|---|---|---|---|---|
| `TinyGo-LICENSE` | `tinygo-org/tinygo` | `LICENSE` | v0.43.0, 108a95cb26df6d5011366312dde0639b08d753cf | `4cb7d99a97ebd57584ea8398898c4b0bbbcb39662330712b43153efdad308766` |
| `Go-LICENSE` | `golang/go` | `LICENSE` | go1.26.6 (identical to go1.25.7, eaf3bc799a221cc375f188e8699c9330c1caf40a) | `911f8f5782931320f5b8d1160a76365b83aea6447ee6c04fa6d5591467db9dad` |
| `wasi-libc-LICENSE` | `WebAssembly/wasi-libc` | `LICENSE` | 1dfe5c302d1c5ab621f7abf04620fae92700fd22 (the commit that TinyGo 0.43.0 pins) | `673f577e363e80e0058bd78214683f045d1d0c63930969a87f01a1d87d7cf1d6` |
| `wasi-libc-LICENSE-MIT` | `WebAssembly/wasi-libc` | `LICENSE-MIT` | 1dfe5c302d1c5ab621f7abf04620fae92700fd22 (the commit that TinyGo 0.43.0 pins) | `23f18e03dc49df91622fe2a76176497404e46ced8a715d9d2b67a7446571cca3` |
| `musl-COPYRIGHT` | `WebAssembly/wasi-libc` | `libc-top-half/musl/COPYRIGHT` | 1dfe5c302d1c5ab621f7abf04620fae92700fd22 (the commit that TinyGo 0.43.0 pins) | `f9bc4423732350eb0b3f7ed7e91d530298476f8fec0c6c427a1c04ade22655af` |
| `cloudlibc-LICENSE` | `WebAssembly/wasi-libc` | `libc-bottom-half/cloudlibc/LICENSE` | 1dfe5c302d1c5ab621f7abf04620fae92700fd22 (the commit that TinyGo 0.43.0 pins) | `c8b789cf5a746611e6300a0cc7750dbf92b61912a709d04e639245f7290656d0` |
