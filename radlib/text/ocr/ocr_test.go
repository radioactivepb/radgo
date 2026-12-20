package ocr

import (
	"context"
	"errors"
	"image"
	"runtime"
	"testing"
)

func TestNewBuiltinWithoutModel(t *testing.T) {
	if len(modelData) != 0 {
		t.Skip("a model is embedded; this test covers the no-model state")
	}
	if _, err := NewBuiltin(nil); !errors.Is(err, ErrModel) {
		t.Errorf("err = %v, want ErrModel", err)
	}
}

func TestBuiltinRecognize(t *testing.T) {
	eng, err := NewBuiltin(nil)
	if errors.Is(err, ErrModel) {
		t.Skip("no trained character model embedded yet (see tools/train)")
	}
	if err != nil {
		t.Fatal(err)
	}
	lines, err := eng.Recognize(context.Background(), image.NewGray(image.Rect(0, 0, 64, 64)))
	if err != nil || len(lines) != 0 {
		t.Errorf("blank image: %v, %v; want no lines", lines, err)
	}
}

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
		if _, err := loadNet(b); !errors.Is(err, ErrModel) {
			t.Errorf("loadNet(%q) = %v, want ErrModel", b, err)
		}
	}
}

func TestLineText(t *testing.T) {
	l := Line{Words: []Word{{Text: "R1"}, {Text: "10k"}}}
	if got := l.Text(); got != "R1 10k" {
		t.Errorf("Text() = %q", got)
	}
}
