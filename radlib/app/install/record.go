package install

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/assoc"
	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radlib/sys/flock"
)

const (
	recordFormat = 1
	// maxRecord is room for some 10,000 files with very long paths
	// (setuppack's limit). save refuses more, so that no install makes a
	// record that Uninstall would then refuse.
	maxRecord       = 32 << 20
	stateInstalling = "installing"
	stateInstalled  = "installed"
)

// record is what Install wrote. It is user-writable, so everything read
// from it is checked before use (SR0 I9).
type record struct {
	Format  int    `json:"format"`
	State   string `json:"state"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Dir     string `json:"dir"`
	// CustomDir: Options.Dir chose Dir. Set in the first write and never
	// changed by a later Install.
	CustomDir bool      `json:"customDir,omitempty"`
	Target    string    `json:"target"`
	Installed time.Time `json:"installed"`
	// Types are the file types and URL schemes Install registered last
	// (see planTypes).
	Types *assoc.Types `json:"types,omitempty"`
	// Registry are the keys Install wrote under HKEY_CURRENT_USER
	// (Windows), each recorded before it is written. Uninstall removes
	// only the uninstall entry for the record's ID, whatever this says.
	Registry []string `json:"registry,omitempty"`
	// Dirs are the folders Install created, each recorded before its mkdir.
	Dirs  []string `json:"dirs,omitempty"`
	Files []entry  `json:"files,omitempty"`

	// index finds an entry by pathKey; indexed is len(Files) when it was
	// made. An entry is looked at before it is trusted.
	index   map[string]int
	indexed int
}

// entry is one file or link Install wrote. An entry without SHA256 or
// Link was planned but not finished; Uninstall leaves such a file.
type entry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256,omitempty"`
	// Next is the hash of the content that is about to replace the file.
	// It is there only while an install runs, or after one was stopped:
	// the file may then have either content. The record keeps it behind a
	// "|" in sha256: a program built with radgo 0.3 refuses fields it does
	// not know, but such a hash only makes it leave the file.
	Next string `json:"-"`
	Link string `json:"link,omitempty"`
}

// has reports whether sum is the content Install wrote.
func (e entry) has(sum string) bool { return sum != "" && (sum == e.SHA256 || sum == e.Next) }

// recordDir is where records live: the user's local data folder.
func recordDir(d *dirs.Dirs) string {
	base := d.DataHome()
	if runtime.GOOS == "windows" {
		base = d.StateHome() // %LOCALAPPDATA%, not the roaming profile
	}
	if base == "" {
		return ""
	}
	return filepath.Join(base, "radlib-install")
}

func recordPath(d *dirs.Dirs, id string) (string, error) {
	dir := recordDir(d)
	if dir == "" || !filepath.IsAbs(dir) {
		return "", errors.New("install: no user data folder")
	}
	return filepath.Join(dir, id+".json"), nil
}

func readRecord(d *dirs.Dirs, id string) (*record, error) {
	p, err := recordPath(d, id)
	if err != nil {
		return nil, err
	}
	// A FIFO or device in its place would block or mislead the read.
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, err
	} else if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("install: record %s is not a regular file", p)
	}
	f, err := os.OpenFile(p, os.O_RDONLY|recordOpenFlags, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if ofi, err := f.Stat(); err != nil || !ofi.Mode().IsRegular() || !os.SameFile(fi, ofi) {
		return nil, fmt.Errorf("install: record %s changed while opening it", p)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxRecord+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxRecord {
		return nil, fmt.Errorf("install: record %s is too large", p)
	}
	var r record
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("install: record %s: %v", p, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("install: record %s: trailing data", p)
	}
	for i := range r.Files {
		e := &r.Files[i]
		e.SHA256, e.Next, _ = strings.Cut(e.SHA256, "|")
	}
	if err := r.check(id); err != nil {
		return nil, fmt.Errorf("install: record %s: %v", p, err)
	}
	return &r, nil
}

// check validates the shape of a record read from disk.
func (r *record) check(id string) error {
	if r.Format != recordFormat {
		return fmt.Errorf("format %d, want %d", r.Format, recordFormat)
	}
	if r.ID != id {
		return fmt.Errorf("names ID %q", r.ID)
	}
	if r.State != stateInstalling && r.State != stateInstalled {
		return fmt.Errorf("state %q", r.State)
	}
	if err := checkComponent("name", r.Name); err != nil {
		return err
	}
	abs := func(p string) bool { return p != "" && filepath.IsAbs(p) && filepath.Clean(p) == p }
	// The install folder (which roots trusts) must be a drive-letter path
	// on Windows; entries must lie under it or under the platform's own
	// folders, which may be redirected to a network share.
	if !abs(r.Dir) || !localPath(r.Dir) {
		return fmt.Errorf("dir %q is not a clean absolute path", r.Dir)
	}
	// On macOS the target is the bundle, which is the install folder.
	if r.Target != "" && !(runtime.GOOS == "darwin" && r.Target == r.Dir) && !within(r.Target, r.Dir) {
		return fmt.Errorf("target %q is not inside %q", r.Target, r.Dir)
	}
	for _, p := range r.Dirs {
		if !abs(p) {
			return fmt.Errorf("folder %q is not a clean absolute path", p)
		}
	}
	for _, e := range r.Files {
		if !abs(e.Path) {
			return fmt.Errorf("file %q is not a clean absolute path", e.Path)
		}
	}
	return nil
}

// lockRecords takes the lock that runs one Install or Uninstall at a
// time for the user, so two of them cannot each read the record and
// then save over the other's entries. The lock file stays in the
// records folder: removing it would let a waiting process lock a file
// that a third one no longer sees.
func lockRecords(ctx context.Context, d *dirs.Dirs) (unlock func(), err error) {
	dir := recordDir(d)
	if dir == "" || !filepath.IsAbs(dir) {
		return nil, errors.New("install: no user data folder")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	p := filepath.Join(dir, ".lock")
	if fi, err := os.Lstat(p); err == nil && !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("install: %s is not a regular file", p)
	}
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := flock.LockContext(ctx, f, flock.Exclusive); err != nil {
		f.Close()
		return nil, fmt.Errorf("install: waiting for another install or uninstall: %w", err)
	}
	return func() { f.Close() }, nil
}

func (r *record) save(d *dirs.Dirs) error {
	p, err := recordPath(d, r.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	out := *r
	out.Files = slices.Clone(r.Files)
	for i := range out.Files {
		if e := &out.Files[i]; e.Next != "" {
			e.SHA256 += "|" + e.Next
		}
	}
	b, err := json.MarshalIndent(&out, "", "\t")
	if err != nil {
		return err
	}
	if len(b) >= maxRecord {
		return fmt.Errorf("install: too many files (%d) for the record", len(r.Files))
	}
	return atomicfile.WriteFile(p, append(b, '\n'), &atomicfile.Options{Perm: 0o600})
}

func (r *record) remove(d *dirs.Dirs) error {
	p, err := recordPath(d, r.ID)
	if err != nil {
		return err
	}
	var wait patience
	return wait.remove(p)
}

// pathKey is the same for two paths that name one file: Windows does not
// tell "Readme" from "README".
func pathKey(p string) string {
	if foldCase {
		return strings.ToLower(p)
	}
	return p
}

// find returns the index of path's entry, or -1.
func (r *record) find(path string) int {
	k := pathKey(path)
	if i, ok := r.index[k]; r.index != nil && r.indexed == len(r.Files) && (!ok || pathKey(r.Files[i].Path) == k) {
		if !ok {
			return -1
		}
		return i
	}
	r.index = make(map[string]int, len(r.Files))
	r.indexed = len(r.Files)
	at := -1
	for i, e := range r.Files {
		ek := pathKey(e.Path)
		if _, ok := r.index[ek]; !ok {
			r.index[ek] = i
			if ek == k {
				at = i
			}
		}
	}
	return at
}

// setEntry adds e or replaces the entry with the same path, whose
// spelling e's replaces.
func (r *record) setEntry(e entry) {
	if i := r.find(e.Path); i >= 0 {
		r.Files[i] = e
		return
	}
	r.Files = append(r.Files, e)
	r.index[pathKey(e.Path)] = len(r.Files) - 1
	r.indexed = len(r.Files)
}

func (r *record) entry(path string) (entry, bool) {
	if i := r.find(path); i >= 0 {
		return r.Files[i], true
	}
	return entry{}, false
}

// localPath reports whether p is a drive-letter path on Windows (not a
// UNC or device path, which would make Uninstall reach a network
// server); on other systems every path is.
func localPath(p string) bool {
	if runtime.GOOS != "windows" {
		return true
	}
	if len(p) < 3 {
		return false
	}
	c := p[0] | 0x20
	return c >= 'a' && c <= 'z' && p[1] == ':' && (p[2] == '\\' || p[2] == '/') && !remoteDrive(p)
}

// remoteDrive reports whether p's drive letter is a mapped network
// drive (set on Windows).
var remoteDrive = func(string) bool { return false }

// resolved returns dir with links resolved, also when its last parts do
// not exist yet (the nearest existing folder is resolved and the rest
// joined), so Install and a later Uninstall see the same path.
// It fails on a link that leads nowhere (dangling or looping); other
// failures (no permission, a volume mount Go cannot read, a missing
// drive) give the path as written.
func resolved(dir string) (string, error) {
	tail := ""
	for p := dir; ; p = filepath.Dir(p) {
		real, err := filepath.EvalSymlinks(p)
		if err == nil {
			return filepath.Join(real, tail), nil
		}
		fi, lerr := os.Lstat(p)
		if lerr == nil && fi.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("install: resolving %s: %w", dir, err)
		}
		if !errors.Is(lerr, fs.ErrNotExist) || filepath.Dir(p) == p {
			return dir, nil
		}
		tail = filepath.Join(filepath.Base(p), tail)
	}
}

// samePathName reports whether two clean paths name the same place,
// ignoring case on Windows as its file systems do.
func samePathName(a, b string) bool {
	return a == b || foldCase && strings.EqualFold(a, b)
}

// foldCase is whether paths that differ only in case name one file. A
// variable so that tests on other systems can look at the decisions made
// for Windows.
var foldCase = runtime.GOOS == "windows"

// within reports whether p lies strictly inside dir (both clean).
func within(p, dir string) bool {
	if dir == "" || p == dir {
		return false
	}
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// iconSizes are the hicolor sizes Install writes when App.Icon is set.
var iconSizes = []int{16, 24, 32, 48, 64, 128, 256, 512}

// roots are the folders Uninstall may remove files from: the install
// folder and the platform's menu, icon and link folders. A recorded
// path outside all of them is never touched.
type roots struct {
	dir    string   // the install folder (files inside it)
	target string   // the program, which app/update replaces in place
	custom bool     // dir came from Options.Dir, not the default
	parent string   // the install folder's parent (only the folder itself)
	others []string // platform folders (files and created subfolders)
	owned  []string // files in others named for the app (see plannedOurs)
	// stranded are files moveRunning moved out and could not move back.
	stranded []string
	retries  int // how often removeEntry waited for a file in use
}

// strandedError is moveRunning's error when it moved a file it should
// not have and could not move it back from path.
type strandedError struct {
	path string
	err  error
}

func (e *strandedError) Error() string { return e.err.Error() }

// folders are the platform's folders for one app.
type folders struct {
	def    string   // the default install folder
	others []string // the menu, icon, link and shortcut folders
	// owned are the files in others that Install names for the app
	// itself: the desktop file and icons on Linux, the shortcuts on
	// Windows.
	owned []string
	// alt are other default install folders (macOS: ~/Applications/<Name>.app
	// when /Applications is not writable).
	alt []string
}

// usable is roots for a record that was read from disk: a refusal names
// the record's file, which is what has to go before the program can be
// installed again (see "A record that is refused" in the package doc).
func (r *record) usable(d *dirs.Dirs) error {
	_, err := r.roots(d)
	if err == nil {
		return nil
	}
	p, perr := recordPath(d, r.ID)
	if perr != nil {
		return err
	}
	return fmt.Errorf("install: record %s is refused: %w", p, err)
}

// roots checks the record's Dir against the rules of SR0 I9 and returns
// the folders Uninstall may work in.
func (r *record) roots(d *dirs.Dirs) (*roots, error) {
	pf, err := platformRoots(d, r.ID, r.Name)
	if err != nil {
		return nil, err
	}
	def, others := pf.def, pf.others
	if r.CustomDir && runtime.GOOS == "darwin" {
		return nil, errors.New("install: a chosen folder is not supported on macOS")
	}
	if r.CustomDir {
		if err := checkCustomDir(d, r.Dir); err != nil {
			return nil, err
		}
	} else if r.Dir != def && !slices.Contains(pf.alt, r.Dir) {
		return nil, fmt.Errorf("install: recorded folder %q is not the default %q", r.Dir, def)
	}
	for _, o := range others {
		if samePathName(o, r.Dir) || within(o, r.Dir) || within(r.Dir, o) {
			return nil, fmt.Errorf("install: folder %q overlaps %q", r.Dir, o)
		}
	}
	return &roots{dir: r.Dir, target: r.Target, custom: r.CustomDir, parent: filepath.Dir(r.Dir), others: others, owned: pf.owned}, nil
}

// checkCustomDir applies the Options.Dir rules. They also limit what a
// changed record can point Uninstall at: never a root, a standard folder
// of the user's, a folder that holds one, or the records folder.
func checkCustomDir(d *dirs.Dirs, dir string) error {
	if dir == "" || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !localPath(dir) {
		return fmt.Errorf("install: folder %q is not a clean absolute path on a local drive", dir)
	}
	if filepath.Dir(dir) == dir {
		return fmt.Errorf("install: folder %q is a root", dir)
	}
	std := []string{d.Home(), d.ConfigHome(), d.DataHome(), d.StateHome(), d.CacheHome(), d.BinHome(), recordDir(d)}
	for _, f := range dirs.Folders {
		std = append(std, d.User(f))
	}
	// The usual names too: on Linux without user-dirs.dirs, User gives
	// the home folder for most of them.
	if h := d.Home(); h != "" {
		for _, n := range []string{"Desktop", "Documents", "Downloads", "Music", "Pictures", "Videos", "Movies", "Templates", "Public", "Library", "Applications"} {
			std = append(std, filepath.Join(h, n))
		}
	}
	// The path as written, and resolved: a link or junction higher up
	// must not lead to a standard folder either.
	paths := []string{dir}
	real, err := resolved(dir)
	if err != nil {
		return err
	}
	if real != dir {
		if !localPath(real) {
			return fmt.Errorf("install: folder %q leads to %q, not on a local drive", dir, real)
		}
		paths = append(paths, real)
	}
	dfi, derr := os.Stat(dir)
	for _, s := range slices.Clone(std) {
		// A standard folder that is itself a link counts where it leads.
		if s != "" {
			if rs, err := resolved(s); err == nil && rs != s {
				std = append(std, rs)
			}
		}
	}
	for _, s := range std {
		if s == "" {
			continue
		}
		for _, p := range paths {
			if samePathName(p, s) || within(s, p) {
				return fmt.Errorf("install: folder %q is or contains the standard folder %q", dir, s)
			}
		}
		if derr == nil {
			if sfi, err := os.Stat(s); err == nil && os.SameFile(dfi, sfi) {
				return fmt.Errorf("install: folder %q is the standard folder %q", dir, s)
			}
		}
	}
	if rd := recordDir(d); rd != "" && within(dir, rd) {
		return fmt.Errorf("install: folder %q is inside the records folder", dir)
	}
	return nil
}

// openRoot opens an os.Root on the install folder for removals. A folder
// that is itself a symlink is refused (SR0 I9: never follow a symlink),
// so a link planted there cannot point Uninstall at another folder. The
// platform folders (applications, hicolor, ~/.local/bin) come from the
// environment, not the record, and may be links (dotfile managers do
// that); they are opened with os.OpenRoot.
func openRoot(dir string) (*os.Root, error) {
	fi, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("install: %s is not a folder", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if rfi, err := root.Stat("."); err != nil || !os.SameFile(fi, rfi) {
		root.Close()
		return nil, fmt.Errorf("install: %s changed while opening it", dir)
	}
	return root, nil
}

// locate finds the root a file path lies in.
func (rs *roots) locate(p string) (root, rel string, ok bool) {
	if within(p, rs.dir) {
		rel, _ := filepath.Rel(rs.dir, p)
		return rs.dir, rel, true
	}
	for _, o := range rs.others {
		if within(p, o) {
			rel, _ := filepath.Rel(o, p)
			return o, rel, true
		}
	}
	return "", "", false
}

// locateDir finds the root a created folder lies in: the install folder
// itself counts, a root never does.
func (rs *roots) locateDir(p string) (root, rel string, ok bool) {
	if p == rs.dir {
		return rs.parent, filepath.Base(p), true
	}
	return rs.locate(p)
}

// removeEntry removes a recorded file or link through an os.Root on its
// folder, only if it is still what Install wrote. It reports whether the
// path is gone. A file another program has open for a moment (Explorer
// reading a shortcut, a virus scanner) is tried again for up to 2 seconds
// in all.
func (rs *roots) removeEntry(e entry) bool {
	for {
		gone, err := rs.tryRemove(e)
		if gone || err == nil || !inUse(err) || rs.retries >= 20 {
			return gone
		}
		rs.retries++
		time.Sleep(100 * time.Millisecond)
	}
}

// inUse reports whether err says that another program has the file open
// (set on Windows, where that stops a removal).
var inUse = func(error) bool { return false }

// tryRemove is one try of removeEntry. err is why opening or removing
// the file failed.
func (rs *roots) tryRemove(e entry) (gone bool, err error) {
	rootDir, rel, ok := rs.locate(e.Path)
	if !ok {
		return false, nil
	}
	open := os.OpenRoot
	if rootDir == rs.dir {
		open = openRoot
	}
	root, err := open(rootDir)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist), nil
	}
	defer root.Close()
	fi, err := root.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, nil
	}
	// Set when the file's content is what Install wrote.
	hashed := false
	switch {
	case e.Link != "":
		if fi.Mode()&fs.ModeSymlink == 0 {
			return false, nil
		}
		// Lstat through the root showed the link inside it; read the link
		// itself, never what it points to. (os.Root has no Readlink in Go
		// 1.24; a folder swapped in between can only make the compare
		// fail, and the removal below stays inside the root.)
		if t, err := os.Readlink(filepath.Join(rootDir, rel)); err != nil || t != e.Link {
			return false, nil
		}
	case rootDir == rs.dir && !rs.custom && e.Path == rs.target,
		e.SHA256 == "" && e.Next == "" && rs.plannedOurs(e.Path):
		// The record's claim is enough for the program in the default
		// install folder, which is named for the app's ID (app/update
		// replaces it in place), and for a planned file (an install
		// stopped between the rename and the hash) whose name carries the
		// ID; see plannedOurs. In a folder of the caller's choosing
		// (Options.Dir) only the hash counts.
		if !fi.Mode().IsRegular() {
			return false, nil
		}
	case e.SHA256 != "" || e.Next != "":
		if !fi.Mode().IsRegular() {
			return false, nil
		}
		f, err := root.Open(rel)
		if err != nil {
			return false, err
		}
		sum, err := contentSum(e.Path, f)
		same := err == nil && e.has(sum)
		if err == nil && !same {
			if _, err = f.Seek(0, io.SeekStart); err == nil {
				same = rs.ourShortcut(e.Path, f, rs.target)
			}
		}
		ofi, serr := f.Stat()
		f.Close()
		if err != nil || serr != nil || !os.SameFile(fi, ofi) || !same {
			return false, nil
		}
		hashed = true
	default:
		return false, nil // planned in an Options.Dir folder: content unknown
	}
	err = root.Remove(rel)
	// The program, and an uninstaller (Options.Uninstaller) that runs
	// this Uninstall, cannot be removed while they run. The uninstaller
	// goes only with its recorded content, so a changed record cannot
	// make Uninstall move a file it would not otherwise remove.
	running := e.Path == rs.target || hashed && rootDir == rs.dir && runsFrom(fi)
	if err != nil && running && moveRunning != nil {
		err = moveRunning(root, rootDir, rel)
		var se *strandedError
		if errors.As(err, &se) {
			rs.stranded = append(rs.stranded, se.path)
		}
	}
	return err == nil, err
}

// plannedOurs reports whether a planned (unhashed) entry at p counts as
// Install's: anything in the default install folder, which is named for
// the app, and in the platform folders exactly the files Install names
// for the app (folders.owned). Not the command link, whose name the
// caller chose, not another app whose ID starts with this one, and
// nothing in an Options.Dir folder.
func (rs *roots) plannedOurs(p string) bool {
	if within(p, rs.dir) {
		return !rs.custom
	}
	return slices.Contains(rs.owned, p)
}

// removeDirs removes the folders Install created, deepest first, when
// they are empty. It returns the install folder if it had to stay.
func (rs *roots) removeDirs(created []string) (kept []string) {
	ds := slices.Clone(created)
	slices.SortFunc(ds, func(a, b string) int {
		return strings.Count(b, string(filepath.Separator)) - strings.Count(a, string(filepath.Separator))
	})
	for _, p := range ds {
		rootDir, rel, ok := rs.locateDir(p)
		if !ok {
			continue
		}
		// The parent root serves only the install folder itself, removed
		// if empty: a symlinked parent (a moved ~/.local/share) is fine.
		open := os.OpenRoot
		if rootDir == rs.dir {
			open = openRoot
		}
		root, err := open(rootDir)
		if err != nil {
			continue
		}
		fi, err := root.Lstat(rel)
		if err == nil && fi.IsDir() {
			if !rs.custom && (p == rs.dir || rootDir == rs.dir) {
				removeTemps(root, rel)
			}
			if err := root.Remove(rel); err != nil && p == rs.dir {
				kept = append(kept, p)
			}
		}
		root.Close()
	}
	return kept
}

// removeTemps removes the temporary files an install that was stopped
// left in rel, which is or is in the default install folder, which is named for the app's ID
// (writeFile's ".radlib-install-*"): they are never recorded.
func removeTemps(root *os.Root, rel string) {
	sub, err := root.OpenRoot(rel)
	if err != nil {
		return
	}
	defer sub.Close()
	d, err := sub.Open(".")
	if err != nil {
		return
	}
	names, _ := d.Readdirnames(-1)
	d.Close()
	for _, n := range names {
		if !strings.HasPrefix(n, ".radlib-install-") {
			continue
		}
		if fi, err := sub.Lstat(n); err == nil && (fi.Mode().IsRegular() || fi.Mode()&fs.ModeSymlink != 0) {
			sub.Remove(n)
		}
	}
}

// runningExe is the running program's file; a test replaces it.
var runningExe = os.Executable

// runsFrom reports whether fi is the running program.
func runsFrom(fi fs.FileInfo) bool {
	exe, err := runningExe()
	if err != nil {
		return false
	}
	efi, err := os.Stat(exe)
	return err == nil && os.SameFile(fi, efi)
}

// moveRunning, when set, moves the program at rel inside root (the
// folder dir) out of the way after a removal failed: Windows cannot
// remove a running program, but it can rename it.
var moveRunning func(root *os.Root, dir, rel string) error

// updateFiles returns the names app/update leaves beside target in its
// folder: the kept previous version ".<name>.previous", a staged update
// ".<name>.new-<hex>" and a program moved aside ".<name>.old-<hex>"
// (see update.PreviousPath).
func updateFiles(names []string, target string) []string {
	base := pathKey("." + target)
	var out []string
	for _, n := range names {
		k := pathKey(n)
		if k == base+".previous" {
			out = append(out, n)
			continue
		}
		for _, tag := range []string{".new-", ".old-"} {
			if rest, ok := strings.CutPrefix(k, base+tag); ok && len(rest) == 12 {
				if _, err := hex.DecodeString(rest); err == nil {
					out = append(out, n)
				}
			}
		}
	}
	return out
}

// removeUpdateFiles removes what app/update left beside the program in
// the install folder. In the default folder, which is named for the app,
// those names are Install's own (as the program is): files and links go
// whatever their content. A folder (a staged archive) is left, as Uninstall
// never removes a tree. In an Options.Dir folder nothing is removed. What
// stays is returned.
func (rs *roots) removeUpdateFiles() (left []string) {
	if rs.target == "" || filepath.Dir(rs.target) != rs.dir {
		return nil
	}
	root, err := openRoot(rs.dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	d, err := root.Open(".")
	if err != nil {
		return nil
	}
	names, _ := d.Readdirnames(-1)
	d.Close()
	for _, n := range updateFiles(names, filepath.Base(rs.target)) {
		fi, err := root.Lstat(n)
		if err != nil {
			continue
		}
		if rs.custom || fi.IsDir() {
			left = append(left, filepath.Join(rs.dir, n))
			continue
		}
		err = root.Remove(n)
		if err != nil && moveRunning != nil {
			// An old version that was moved aside may still run.
			err = moveRunning(root, rs.dir, n)
			var se *strandedError
			if errors.As(err, &se) {
				rs.stranded = append(rs.stranded, se.path)
			}
		}
		if err != nil {
			left = append(left, filepath.Join(rs.dir, n))
		}
	}
	return left
}

// hashFile is contentSum of the file at path.
func hashFile(path string) (string, error) { return sumFile(path, path) }

// sumFile is contentSum(path, ...) of the content of file.
func sumFile(path, file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return contentSum(path, f)
}

// isDesktop reports whether p is a desktop file in an applications folder.
func isDesktop(p string) bool {
	return strings.HasSuffix(p, ".desktop") && filepath.Base(filepath.Dir(p)) == "applications"
}

// maxDesktop is the largest desktop file contentSum reads.
const maxDesktop = 1 << 20

// contentSum is the SHA-256 the record keeps for path's content r. For a
// desktop file it leaves out MimeType lines: sys/assoc rewrites those in
// place (Register at run time, Unregister during Uninstall), and that
// does not make the file the user's.
func contentSum(path string, r io.Reader) (string, error) {
	if !isDesktop(path) {
		return hashReader(r)
	}
	b, err := io.ReadAll(io.LimitReader(r, maxDesktop+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxDesktop {
		return "", fmt.Errorf("install: %s is too large for a desktop file", path)
	}
	h := sha256.New()
	for _, line := range bytes.SplitAfter(b, []byte("\n")) {
		k, _, ok := bytes.Cut(line, []byte("="))
		if ok && string(bytes.TrimSpace(k)) == "MimeType" {
			continue
		}
		h.Write(line)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashReader(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
