package icontheme_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/sys/icontheme"
)

// Find an icon in the user's theme, for a 32-pixel button on a
// double-density screen.
func Example() {
	ctx := context.Background()
	t := &icontheme.Theme{Name: icontheme.UserTheme(ctx)}
	path, err := t.Find("folder", 32, 2)
	if errors.Is(err, icontheme.ErrNotFound) {
		fmt.Println("no folder icon: use a bundled one")
		return
	}
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("folder icon:", path)
}

// FindAny tries names best first, as a file manager does for a file type:
// the specific type, then the generic icon for its kind.
func ExampleTheme_FindAny() {
	// A tiny theme in a temporary directory stands in for the system's.
	root, _ := os.MkdirTemp("", "icons")
	defer os.RemoveAll(root)
	dir := filepath.Join(root, "hicolor", "48x48", "mimetypes")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(root, "hicolor", "index.theme"),
		[]byte("[Icon Theme]\nDirectories=48x48/mimetypes\n\n[48x48/mimetypes]\nSize=48\nType=Fixed\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "text-x-generic.png"), nil, 0o644)

	t := &icontheme.Theme{Name: "hicolor", Path: []string{root}}
	path, err := t.FindAny([]string{"text-x-go", "text-x-generic"}, 48, 1)
	if err != nil {
		fmt.Println(err)
		return
	}
	rel, _ := filepath.Rel(root, path)
	fmt.Println(filepath.ToSlash(rel))
	// Output: hicolor/48x48/mimetypes/text-x-generic.png
}

// Load returns the file's bytes; its extension tells the format.
func ExampleTheme_Load() {
	t := &icontheme.Theme{Name: icontheme.UserTheme(context.Background())}
	data, path, err := t.Load("audio-volume-muted-symbolic", 16, 1)
	if err != nil {
		fmt.Println(err)
		return
	}
	switch filepath.Ext(path) {
	case ".svg":
		fmt.Println("SVG,", len(data), "bytes") // decode with image/svg
	case ".png":
		fmt.Println("PNG,", len(data), "bytes") // decode with image/png
	}
}
