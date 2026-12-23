package window

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
)

// dropFolder is the folder an App keeps the files of its drops and drags
// in, one numbered folder for each, made on first use.
type dropFolder struct {
	root string
	n    int
}

// next makes the folder of one drop or drag.
func (d *dropFolder) next() (string, error) {
	if d.root == "" {
		root, err := os.MkdirTemp(os.TempDir(), "radui-drop-*")
		if err != nil {
			return "", err
		}
		d.root = root
	}
	d.n++
	dir := filepath.Join(d.root, strconv.Itoa(d.n))
	err := os.Mkdir(dir, 0o700)
	if errors.Is(err, fs.ErrNotExist) {
		// Something cleaned the temporary folder up while the app ran, as
		// Windows' Storage Sense does.
		d.root = ""
		return d.next()
	}
	return dir, err
}

// remove deletes the folder and all in it, as far as no one holds it
// open.
func (d *dropFolder) remove() {
	if d.root != "" && os.RemoveAll(d.root) == nil {
		d.root = ""
	}
}
