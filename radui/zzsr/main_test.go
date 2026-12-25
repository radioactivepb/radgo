package main

import (
	"strings"
	"testing"
)

func TestShell(t *testing.T) {
	s := &shell{out: make(chan string, 1024)}
	s.Write([]byte("hx\x7fello\rfull\rq"))
	s.Close()
	var b strings.Builder
	for o := range s.out {
		b.WriteString(o)
	}
	if want := "hx\b \bello\r\nThe answer is forty two.\r\n$ full\r\n\x1b[?1049h\x1b[2J\x1b[HFull screen program\r\n\r\nPress q to leave.\x1b[?1049l"; b.String() != want {
		t.Errorf("%q", b.String())
	}
}
