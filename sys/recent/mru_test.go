package recent

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRecentMRU(t *testing.T) {
	p := filepath.Join(t.TempDir(), "recent.json")
	m, err := OpenMRU(p, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Items()) != 0 {
		t.Fatal("new MRU not empty")
	}
	for _, s := range []string{"a", "b", "c", "a", "d"} {
		if err := m.Add(s); err != nil {
			t.Fatal(err)
		}
	}
	if got := m.Items(); !slices.Equal(got, []string{"d", "a", "c"}) {
		t.Errorf("Items = %v", got)
	}
	if err := m.Remove("a"); err != nil {
		t.Fatal(err)
	}
	m2, err := OpenMRU(p, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := m2.Items(); !slices.Equal(got, []string{"d", "c"}) {
		t.Errorf("reopened Items = %v", got)
	}
	if err := m2.Clear(); err != nil {
		t.Fatal(err)
	}
	m3, _ := OpenMRU(p, 0)
	if len(m3.Items()) != 0 {
		t.Error("Clear not saved")
	}
	if m.Add("") == nil || m.Add("\xff") == nil {
		t.Error("bad item accepted")
	}
}

func TestRecentMRUFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "m.json")
	os.WriteFile(p, []byte(`{"items":["a","","a","b","c","d"]}`), 0o600)
	m, err := OpenMRU(p, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Items(); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("Items = %v", got)
	}
	os.WriteFile(p, []byte("{bad"), 0o600)
	if _, err := OpenMRU(p, 0); err == nil {
		t.Error("damaged file opened")
	}
	os.WriteFile(p, []byte(`{"items":["`+strings.Repeat("x", maxMRUFile)+`"]}`), 0o600)
	if _, err := OpenMRU(p, 0); !errors.Is(err, ErrTooLarge) {
		t.Errorf("large file: %v", err)
	}
	// A write that fails leaves the list as it was.
	m, _ = OpenMRU(filepath.Join(dir, "no", "such", "m.json"), 0)
	if err := m.Add("x"); err == nil || len(m.Items()) != 0 {
		t.Errorf("Add into a missing folder: %v, %v", err, m.Items())
	}
}
