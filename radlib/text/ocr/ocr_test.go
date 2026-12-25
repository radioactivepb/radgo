package ocr

import (
	"errors"
	"runtime"
	"testing"
)

func TestNewWindowsOtherSystems(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("covers non-Windows systems")
	}
	if _, err := NewWindows(nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("err = %v, want ErrUnsupported", err)
	}
}

func TestLoadNetRejectsBadModel(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("ROCR"), []byte("XXXX\x01\x00\x00\x00\x02\x00\x00\x00\x01\x00\x00\x00a")} {
		if _, err := loadNet(b); !errors.Is(err, errModel) {
			t.Errorf("loadNet(%q) = %v, want errModel", b, err)
		}
	}
}

func TestLineText(t *testing.T) {
	l := Line{Words: []Word{{Text: "R1"}, {Text: "10k"}}}
	if got := l.Text(); got != "R1 10k" {
		t.Errorf("Text() = %q", got)
	}
}
