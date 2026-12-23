package window

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// dropFolderName starts the name of every drop folder. The number of the
// process that made it follows, then "-" and a random part.
const dropFolderName = "radui-drop-"

// dropFolder is the folder an App keeps the files of its drops and drags
// in, one numbered folder for each, made on first use.
type dropFolder struct {
	root string
	n    int
	// alive reports whether a process runs. If set, the first folder an App
	// makes has those removed that ended processes left (sweepDrops).
	alive func(pid int) bool
}

// next makes the folder of one drop or drag.
func (d *dropFolder) next() (string, error) {
	if d.root == "" {
		tmp := os.TempDir()
		root, err := os.MkdirTemp(tmp, fmt.Sprintf("%s%d-*", dropFolderName, os.Getpid()))
		if err != nil {
			return "", err
		}
		d.root = root
		if d.alive != nil {
			go sweepDrops(tmp, d.alive) // it may be much to delete
			d.alive = nil
		}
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

// sweepDrops deletes the drop folders in tmp whose process has ended: it
// crashed, was killed, did not close its App, or another program still
// had one of the files open then. A folder whose number a new process has
// by now stays for a later sweep.
func sweepDrops(tmp string, alive func(pid int) bool) {
	entries, _ := os.ReadDir(tmp)
	for _, e := range entries {
		name, ok := strings.CutPrefix(e.Name(), dropFolderName)
		if !ok || !e.IsDir() {
			continue
		}
		num, _, ok := strings.Cut(name, "-")
		// Not over 31 bits: cut to Windows' 32, a longer number would ask
		// about another process.
		if pid, err := strconv.ParseUint(num, 10, 31); ok && err == nil && pid > 0 && !alive(int(pid)) {
			os.RemoveAll(filepath.Join(tmp, e.Name()))
		}
	}
}
