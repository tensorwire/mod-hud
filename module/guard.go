package main

// runWithRecover runs fn and returns (nil, true) if fn panics, so a panic in any event or render hook never traps or
// exits mod.wasm.
func runWithRecover(fn func() []byte) (res []byte, recovered bool) {
	defer func() {
		if recover() != nil {
			res = nil
			recovered = true
		}
	}()
	return fn(), false
}
