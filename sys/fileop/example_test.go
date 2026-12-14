package fileop_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radlib-go/v2/sys/fileop"
)

func Example() {
	dir, _ := os.MkdirTemp("", "fileop-example")
	defer os.RemoveAll(dir)
	src := filepath.Join(dir, "notes.txt")
	dst := filepath.Join(dir, "backup")
	os.WriteFile(src, []byte("hello"), 0o644)
	os.Mkdir(dst, 0o755)
	os.WriteFile(filepath.Join(dst, "notes.txt"), []byte("older"), 0o644)

	err := fileop.Copy(context.Background(), []string{src}, dst, &fileop.Options{
		OnConflict: func(dst string, isDir bool) (fileop.Resolution, bool) {
			fmt.Println("exists:", filepath.Base(dst))
			return fileop.KeepBoth, true
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	b, _ := os.ReadFile(filepath.Join(dst, "notes (2).txt"))
	fmt.Println(string(b))
	// Output:
	// exists: notes.txt
	// hello
}

func ExampleMove() {
	dir, _ := os.MkdirTemp("", "fileop-example")
	defer os.RemoveAll(dir)
	os.MkdirAll(filepath.Join(dir, "Downloads/album"), 0o755)
	os.WriteFile(filepath.Join(dir, "Downloads/album/track.ogg"), make([]byte, 1000), 0o644)
	os.Mkdir(filepath.Join(dir, "Music"), 0o755)

	err := fileop.Move(context.Background(), []string{filepath.Join(dir, "Downloads/album")}, filepath.Join(dir, "Music"), &fileop.Options{
		OnProgress: func(p fileop.Progress) {
			if p.FilesDone == p.FilesTotal {
				fmt.Printf("%d of %d files, %d bytes\n", p.FilesDone, p.FilesTotal, p.BytesDone)
			}
		},
	})
	fmt.Println(err)
	// Output:
	// 1 of 1 files, 1000 bytes
	// <nil>
}

func ExampleUniqueName() {
	dir, _ := os.MkdirTemp("", "fileop-example")
	defer os.RemoveAll(dir)
	os.WriteFile(filepath.Join(dir, "report (2).pdf"), nil, 0o644)
	fmt.Println(filepath.Base(fileop.UniqueName(filepath.Join(dir, "report (2).pdf"))))
	// Output: report (3).pdf
}
