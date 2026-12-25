//go:build linux || darwin

package main

import (
	"image"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The preview decodes pictures on the window's goroutine, so a named pipe
// among the notes must not make it wait for a writer.
func TestDecodeImagePipe(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cat.png")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan image.Image, 1)
	go func() { done <- decodeImage(p) }()
	select {
	case img := <-done:
		if img != nil {
			t.Errorf("got a picture of %v", img.Bounds())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("decodeImage waits for a writer")
	}
}
