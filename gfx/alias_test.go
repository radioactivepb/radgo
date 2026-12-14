package gfx

import (
	"bytes"
	"os"
	"os/exec"
	"testing"

	rgfx "git.radon.win/radon/radlib-go/v2/image/gfx"
)

// TestAliasCurrent fails when alias.go no longer matches radlib-go's
// image/gfx, for example after a radlib-go bump that added an export.
// Run go generate in this directory to fix it.
func TestAliasCurrent(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the generator")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go command")
	}
	want, err := exec.Command("go", "run", "./internal/genalias").Output()
	if err != nil {
		t.Skipf("generator: %v", err)
	}
	have, err := os.ReadFile("alias.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(have, want) {
		t.Fatal("alias.go is out of date with radlib-go image/gfx; run go generate in gfx")
	}
}

func TestAliasesInterchange(t *testing.T) {
	s := NewSurface(4, 4)
	var c Canvas = s
	c.FillRect(Rect{W: 4, H: 4}, RGB(255, 0, 0))
	var r rgfx.Canvas = c // the same type under radlib's name
	if r.(*rgfx.Surface).Pix[2] != 255 {
		t.Fatal("red not drawn")
	}
}
