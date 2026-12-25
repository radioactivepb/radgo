//go:build linux || windows || (darwin && arm64)

package remote

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"git.radon.win/radon/radgo/internal/restart"
)

// An app that starts itself anew in the same process has to leave no helper
// to the new program, which wouldn't know of it.
func TestRestartEndsHelpers(t *testing.T) {
	failed.Store(false)
	a, b := openFake(t, ""), openFake(t, "")
	no := errors.New("no")
	err := restart.Run(func() error {
		for _, d := range []*Device{a, b} {
			select {
			case <-d.proc.ended:
			default:
				t.Error("a helper is still there")
			}
		}
		return no
	})
	if err != no {
		t.Error(err)
	}
	for _, d := range []*Device{a, b} {
		<-d.Lost()
		if err := d.Err(); !errors.Is(err, ErrEnded) {
			t.Errorf("Err = %v", err)
		}
	}
	if Failed() {
		t.Error("that counts as a fault of the driver's")
	}
	openFake(t, "") // goes on working if the restart fails
}

func TestMessageLimit(t *testing.T) {
	message := appendMessage(nil, sayLog, make([]byte, 1000))
	if _, body, err := readMessage(bytes.NewReader(message), 1000); err != nil || len(body) != 1000 {
		t.Errorf("%d bytes, %v", len(body), err)
	}
	if _, body, err := readMessage(bytes.NewReader(message), 999); err == nil || body != nil {
		t.Errorf("%d bytes, %v", len(body), err)
	}
}

// What a driver says never ends the helper by its length.
func TestLongLine(t *testing.T) {
	var b Body
	b.Err(errors.New(strings.Repeat("é", maxSaid)), nil)
	if len(b) > maxSaid/2 {
		t.Errorf("%d bytes", len(b))
	}
	if s := cut("x" + strings.Repeat("é", maxText)); len(s) != maxText-1 || !utf8.ValidString(s) {
		t.Errorf("%d bytes, valid: %v", len(s), utf8.ValidString(s))
	}
	if s := cut("short"); s != "short" {
		t.Error(s)
	}
}
