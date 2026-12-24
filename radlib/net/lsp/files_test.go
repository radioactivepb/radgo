package lsp

import (
	"errors"
	"testing"
	"time"
)

func TestFilesChanged(t *testing.T) {
	c, s := testPair(t, testCaps, nil)
	if err := c.FilesChanged(); err != nil {
		t.Fatal(err)
	}
	if err := c.FilesChanged("file:///w/a.go", "file:///w/b.go"); err != nil {
		t.Fatal(err)
	}
	m, ok := s.Wait("workspace/didChangeWatchedFiles", 1, 5*time.Second)
	if !ok {
		t.Fatal("the server was not told")
	}
	want := `{"changes":[{"type":2,"uri":"file:///w/a.go"},{"type":2,"uri":"file:///w/b.go"}]}`
	if string(m.Params) != want {
		t.Errorf("params %s, want %s", m.Params, want)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.FilesChanged("file:///w/a.go"); !errors.Is(err, ErrClosed) {
		t.Errorf("after Close: %v", err)
	}
}
