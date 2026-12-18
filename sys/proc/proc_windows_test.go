package proc

import (
	"os/exec"
	"strings"
	"testing"
	"unicode/utf8"
)

func procSetsid(*exec.Cmd) {}

func TestProcCapArgsRuneBoundary(t *testing.T) {
	// "é" is two bytes, so MaxArgBytes falls inside one.
	long := "x" + strings.Repeat("é", MaxArgBytes/2)
	got, trunc := capArgs([]string{long, "next"})
	if !trunc || len(got) != 1 || len(got[0]) > MaxArgBytes || !utf8.ValidString(got[0]) {
		t.Errorf("capArgs = %d args, len %d, valid %v, truncated %v", len(got), len(got[0]), utf8.ValidString(got[0]), trunc)
	}
}
