//go:build arm64

package metal

import (
	"os"
	"testing"
)

// RADUI_GPU_TEST=need says that there must be a card.
var need = os.Getenv("RADUI_GPU_TEST")

func missing(t testing.TB, what any) {
	t.Helper()
	if need != "" {
		t.Fatal(what)
	}
	t.Skip(what)
}
