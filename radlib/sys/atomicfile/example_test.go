package atomicfile_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
)

// Save data that is already in memory.
func ExampleWriteFile() {
	dir, _ := os.MkdirTemp("", "atomicfile-example")
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "notes.txt")

	if err := atomicfile.WriteFile(path, []byte("first draft\n"), nil); err != nil {
		log.Fatal(err)
	}
	if err := atomicfile.WriteFile(path, []byte("second draft\n"), nil); err != nil {
		log.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	fmt.Print(string(b))
	// Output: second draft
}

// Stream JSON into a settings file. The deferred Abort removes the
// temporary file if encoding fails; after a successful Commit it does
// nothing.
func ExampleCreate() {
	dir, _ := os.MkdirTemp("", "atomicfile-example")
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "settings.json")

	save := func(settings map[string]any) error {
		f, err := atomicfile.Create(path, &atomicfile.Options{Perm: 0o600})
		if err != nil {
			return err
		}
		defer f.Abort()
		if err := json.NewEncoder(f).Encode(settings); err != nil {
			return err
		}
		return f.Commit()
	}
	if err := save(map[string]any{"theme": "dark", "fontSize": 13}); err != nil {
		log.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	fmt.Print(string(b))
	// Output: {"fontSize":13,"theme":"dark"}
}

// Keep the previous version next to the file, as editors do.
func ExampleOptions_backup() {
	dir, _ := os.MkdirTemp("", "atomicfile-example")
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "todo.txt")

	opt := &atomicfile.Options{Backup: true}
	atomicfile.WriteFile(path, []byte("buy milk\n"), opt)
	atomicfile.WriteFile(path, []byte("buy milk\ncall Sam\n"), opt)

	old, _ := os.ReadFile(path + "~")
	fmt.Print(string(old))
	// Output: buy milk
}

// Move a finished file to a free name, never over one that is there.
func ExampleRenameNoReplace() {
	dir, _ := os.MkdirTemp("", "atomicfile-example")
	defer os.RemoveAll(dir)
	os.WriteFile(filepath.Join(dir, "report.pdf"), []byte("old report"), 0o644)
	download := filepath.Join(dir, "download.part")
	os.WriteFile(download, []byte("new report"), 0o644)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, name := range []string{"report.pdf", "report (2).pdf"} {
		err := atomicfile.RenameNoReplace(ctx, download, filepath.Join(dir, name))
		if errors.Is(err, fs.ErrExist) {
			fmt.Println(name, "is taken")
			continue
		}
		if err != nil {
			// errors.ErrUnsupported: this file system cannot do it.
			log.Fatal(err)
		}
		fmt.Println("saved as", name)
		break
	}
	// Output:
	// report.pdf is taken
	// saved as report (2).pdf
}
