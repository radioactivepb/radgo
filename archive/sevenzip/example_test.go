package sevenzip_test

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing/fstest"

	"git.radon.win/radon/radlib-go/archive/sevenzip"
)

func Example() {
	dir, _ := os.MkdirTemp("", "7z")
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "docs.7z")

	// Write: a 7z archive needs a seekable file.
	f, err := os.Create(path)
	if err != nil {
		panic(err)
	}
	w, err := sevenzip.NewWriter(f, &sevenzip.WriterOptions{Level: 9})
	if err != nil {
		panic(err)
	}
	fw, _ := w.Create(&sevenzip.FileHeader{Name: "readme.txt"})
	io.WriteString(fw, strings.Repeat("seven zip ", 100))
	// Or add a whole tree at once.
	w.AddFS(fstest.MapFS{"src/main.go": {Data: []byte("package main\n")}})
	if err := w.Close(); err != nil {
		panic(err)
	}
	f.Close()

	// Read.
	r, err := sevenzip.OpenReader(path, "")
	if err != nil {
		panic(err)
	}
	defer r.Close()
	for _, f := range r.File {
		if f.IsDir {
			continue
		}
		rc, _ := f.Open()
		n, _ := io.Copy(io.Discard, rc)
		rc.Close()
		fmt.Println(f.Name, n)
	}
	// Output:
	// readme.txt 1000
	// src/main.go 13
}
