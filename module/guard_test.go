package main

import (
	"bytes"
	"testing"
)

func TestRunWithRecoverCatchesPanicAndPassesNormalOutput(t *testing.T) {
	want := []byte(`{"tree":{"kind":"col"}}`)
	got, rec := runWithRecover(func() []byte { return want })
	if rec || !bytes.Equal(got, want) {
		t.Fatalf("normal path: got=%q rec=%v, want %q rec=false", got, rec, want)
	}
	got, rec = runWithRecover(func() []byte {
		panic("boom")
	})
	if !rec || len(got) != 0 {
		t.Fatalf("panic path: got=%q rec=%v, want empty rec=true", got, rec)
	}
}
