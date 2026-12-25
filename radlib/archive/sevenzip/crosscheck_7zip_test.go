package sevenzip

import (
	"bytes"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCross7ZipArchives has the installed 7-Zip (7zz, else 7z) make fresh
// archives with every method and filter it offers and reads them back.
// The tree mixes text, random bytes, long runs and a real executable, so
// filters and multi-block LZMA2 see realistic input.
func TestCross7ZipArchives(t *testing.T) {
	var exe string
	for _, name := range []string{"7zz", "7z"} {
		if p, err := exec.LookPath(name); err == nil {
			exe = p
			break
		}
	}
	if exe == "" {
		t.Skip("7-Zip not installed")
	}
	src := t.TempDir()
	rng := rand.New(rand.NewSource(7))
	text, _ := os.ReadFile("testdata/src/a.txt")
	files := map[string][]byte{
		"text.txt":         bytes.Repeat(text, 1+(3<<20)/max(len(text), 1)),
		"random.bin":       make([]byte, 300000),
		"zeros.bin":        make([]byte, 1<<20),
		"empty":            nil,
		"dir/sub/note.txt": []byte("nested\n"),
	}
	rng.Read(files["random.bin"])
	if self, err := os.Executable(); err == nil {
		b, _ := os.ReadFile(self)
		files["prog"] = b[:min(len(b), 4<<20)]
	}
	for name, b := range files {
		p := filepath.Join(src, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, b, 0o644)
	}
	configs := map[string][]string{
		"lzma2":          {"-m0=LZMA2", "-mx=5"},
		"lzma2-mt":       {"-m0=LZMA2:d=1m:c=256k", "-mmt=4"},
		"lzma2-nonsolid": {"-m0=LZMA2", "-ms=off"},
		"lzma":           {"-m0=LZMA:d=1m"},
		"ppmd":           {"-m0=PPMd:o=16:mem=16m"},
		"bzip2":          {"-m0=BZip2:mt=4"},
		"deflate":        {"-m0=Deflate"},
		"deflate64":      {"-m0=Deflate64"},
		"copy":           {"-m0=Copy"},
		"bcj":            {"-mf=BCJ", "-m0=LZMA2"},
		"bcj2":           {"-mf=BCJ2"},
		"arm64":          {"-mf=ARM64", "-m0=LZMA2"},
		"arm":            {"-mf=ARM", "-m0=LZMA2"},
		"armt":           {"-mf=ARMT", "-m0=LZMA2"},
		"ppc":            {"-mf=PPC", "-m0=LZMA2"},
		"sparc":          {"-mf=SPARC", "-m0=LZMA2"},
		"ia64":           {"-mf=IA64", "-m0=LZMA2"},
		"riscv":          {"-mf=RISCV", "-m0=LZMA2"},
		"delta":          {"-mf=Delta:4", "-m0=LZMA2"},
		"aes":            {"-pSecret1", "-m0=LZMA2"},
		"aes-header":     {"-pSecret1", "-mhe=on", "-m0=PPMd"},
		"header-copy":    {"-mhc=off", "-m0=LZMA2"},
	}
	dir := t.TempDir()
	// The archives are independent: each is made and read at once with
	// the others.
	for name, args := range configs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			arc := filepath.Join(dir, name+".7z")
			cmd := exec.Command(exe, append(append([]string{"a", "-t7z", "-bd", "-r"}, args...), arc, ".")...)
			cmd.Dir = src
			if out, err := cmd.CombinedOutput(); err != nil {
				if strings.Contains(string(out), "E_INVALIDARG") || strings.Contains(string(out), "Unsupported") {
					t.Skip("this 7-Zip does not offer it")
				}
				t.Fatalf("7z: %v\n%s", err, out)
			}
			pw := ""
			if strings.HasPrefix(name, "aes") {
				pw = "Secret1"
			}
			r, err := OpenReader(arc, pw)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			seen := 0
			for _, e := range r.File {
				if e.IsDir {
					continue
				}
				want, ok := files[e.Name]
				if !ok {
					t.Errorf("unexpected %s", e.Name)
					continue
				}
				rc, err := e.Open()
				if err != nil {
					t.Errorf("%s: %v", e.Name, err)
					continue
				}
				got, err := io.ReadAll(rc)
				rc.Close()
				if err != nil || !bytes.Equal(got, want) {
					t.Errorf("%s: %d bytes, %v; want %d bytes", e.Name, len(got), err, len(want))
				}
				seen++
			}
			if seen != len(files) {
				t.Errorf("read %d files, want %d", seen, len(files))
			}
		})
	}
}
