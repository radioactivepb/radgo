package atomicfile_test

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"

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
