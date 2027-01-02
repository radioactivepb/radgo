package install

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/assoc"
	"git.radon.win/radon/radgo/radlib/sys/winname"
)

// This file installs for every user of a Windows computer. It shares no
// record and no folder with the installs for one user: it runs with
// administrator rights, so it touches nothing that a user can change.
// Everything it writes is below Program Files\<Name>, but for the shortcut
// and the registry. Its decisions are tested on every system.

// ErrNotElevated is returned by InstallAllUsers and UninstallAllUsers
// without administrator rights.
//
// Experimental: new in 1.3.
var ErrNotElevated = errors.New("install: needs administrator rights")

// allUsersHost is what the install for all users uses of the system.
type allUsersHost struct {
	elevated func() bool
	// folders returns Program Files and every user's Start menu.
	folders func() (programFiles, startMenu string, err error)
	// checkFolder fails when a user can change what is in the folder or put
	// another in its place.
	checkFolder func(p string) error
	// checkMenu is a smaller check for the Start menu.
	checkMenu func(p string) error
	// lock keeps other installs and updates of the program out.
	lock     func(program string) (unlock func(), err error)
	lockName func(program string) string
	// mkdirPrivate makes a folder that users cannot list, so that nobody
	// has a file in it open and can keep it from being moved.
	mkdirPrivate func(name string) error
	// accessList reads a file's access list, and setAccessList gives it to
	// another as it is.
	accessList    func(name string) ([]byte, error)
	setAccessList func(name string, list []byte) error
	// removeLater removes a file, at the next restart if it is in use.
	removeLater func(name string) error
	shortcut    func(s shortcut) ([]byte, error)
	register    func(ctx context.Context, app assoc.App, t assoc.Types) error
	unregister  func(ctx context.Context, app assoc.App) error
	// location is the InstallLocation of an entry in "Installed apps", and
	// whether there is such an entry.
	location  func(key string) (dir string, found bool)
	setValues func(key string, vals []regValue, empty []string) error
	deleteKey func(key string) error
	changed   func() // tells the shell of new file types
}

// allUsersSys does nothing where installs for all users are not supported.
var allUsersSys *allUsersHost

const (
	// allUsersRecord is the record's name in the install folder.
	allUsersRecord  = ".radgo-setup.json"
	allUsersPrefix  = ".radgo-" // of every name that is not a file of the program
	maxAllUsersFile = 16 << 20
)

// The names of what an install or uninstall leaves when it is cut off, or
// while a program still runs.
var (
	stageName = regexp.MustCompile(`^\.radgo-new-[0-9a-f]{12}$`)
	// updateName is what app/update names beside the program.
	updateName = regexp.MustCompile(`^\..+\.(?:old|new|admin-old|admin-new)-[0-9a-f]{12}$`)
)

// machineRecord is what InstallAllUsers wrote. Only administrators can
// change it, but uninstall.exe trusts it for no path outside its folder.
type machineRecord struct {
	Format    int       `json:"format"` // 1
	State     string    `json:"state"`
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Version   string    `json:"version,omitempty"`
	Installed time.Time `json:"installed"`
	// Files and Dirs are slash paths in the install folder.
	Files []string `json:"files"`
	Dirs  []string `json:"dirs,omitempty"`
	// Uninstaller is one of Files: it goes last.
	Uninstaller string `json:"uninstaller,omitempty"`
	// Shortcut: the Start menu's is ours.
	Shortcut bool         `json:"shortcut,omitempty"`
	Types    *assoc.Types `json:"types,omitempty"` // registered last
}

// errOccupied: the folder is there and is not this program's.
type errOccupied struct{ dir, why string }

func (e *errOccupied) Error() string { return fmt.Sprintf("install: %s %s", e.dir, e.why) }
func (e *errOccupied) Is(t error) bool {
	return t == ErrExists
}

// uninstaller is the file of r that goes last, "" when there is none.
func (r *machineRecord) uninstaller() string {
	for _, p := range r.Files {
		if foldName(p) == foldName(r.Uninstaller) {
			return p
		}
	}
	return ""
}

// machine is the install folder of one program for all users.
type machine struct {
	id, name     string
	programFiles string
	dir, target  string
	shortcut     string
	wait         patience // for files that others have open
}

func newMachine(id, name string) (*machine, error) {
	if allUsersSys == nil {
		return nil, fmt.Errorf("install: for all users: %w", ErrUnsupported)
	}
	if err := checkID(id); err != nil {
		return nil, err
	}
	if err := checkComponent("App.Name", name); err != nil {
		return nil, err
	}
	pf, menu, err := allUsersSys.folders()
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(pf) || !filepath.IsAbs(menu) {
		return nil, errors.New("install: Program Files or the Start menu's folder is unknown")
	}
	dir := filepath.Join(pf, name)
	return &machine{id: id, name: name, programFiles: pf, dir: dir,
		target: filepath.Join(dir, name+".exe"), shortcut: filepath.Join(menu, name+".lnk")}, nil
}

// awayPrefix starts the names of what is moved out of the install folder. It
// is this program's own, so that no other setup program removes a file that
// this one may still put back.
func (m *machine) awayPrefix() string {
	h := sha256.Sum256([]byte(m.id))
	return allUsersPrefix + "old-" + hex.EncodeToString(h[:4]) + "-"
}

// path is where the slash path p of a record is.
func (m *machine) path(p string) string { return filepath.Join(m.dir, filepath.FromSlash(p)) }

// foldName is one form of the names that Windows takes for one.
func foldName(p string) string { return strings.ToLower(strings.ToUpper(p)) }

// read returns the record, nil when there is no folder or an empty one, and
// an error matching ErrExists when the folder belongs to something else.
func (m *machine) read() (*machineRecord, error) {
	fi, err := os.Lstat(m.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, &errOccupied{m.dir, "is there and is no folder"}
	}
	var b []byte
	err = m.wait.again(func() (err error) {
		b, err = readLimit(m.path(allUsersRecord), maxAllUsersFile)
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		ents, err := os.ReadDir(m.dir)
		if err != nil {
			return nil, err
		}
		lock := filepath.Base(allUsersSys.lockName(m.target))
		for _, e := range ents {
			if e.Name() != lock && !strings.HasPrefix(e.Name(), allUsersPrefix) {
				return nil, &errOccupied{m.dir, "is there already and was not made by this setup program: uninstall what is in it first"}
			}
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r machineRecord
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("install: %s: %w", m.path(allUsersRecord), err)
	}
	switch {
	case r.Format != 1:
		return nil, fmt.Errorf("install: %s was written by a newer version", m.path(allUsersRecord))
	case r.ID != m.id || r.Name != m.name:
		return nil, &errOccupied{m.dir, fmt.Sprintf("belongs to another program (%q, %q)", r.ID, r.Name)}
	}
	for _, p := range slices.Concat(r.Files, r.Dirs) {
		if err := checkMachineName(p); err != nil {
			return nil, fmt.Errorf("install: %s: %w", m.path(allUsersRecord), err)
		}
	}
	return &r, nil
}

// checkMachineName lets a slash path in the install folder through that
// Windows keeps as it is written and that is not one of this file's own.
func checkMachineName(p string) error {
	if !filepath.IsLocal(filepath.FromSlash(p)) {
		return fmt.Errorf("%q is not in the install folder", p)
	}
	if err := winname.Path(p); err != nil {
		return err
	}
	if first, _, _ := strings.Cut(p, "/"); strings.HasPrefix(foldName(first), allUsersPrefix) {
		return fmt.Errorf("%q: names that start with %s are taken", p, allUsersPrefix)
	}
	return nil
}

func readLimit(name string, limit int64) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = fmt.Errorf("install: %s is larger than %d bytes", name, limit)
	}
	return b, err
}

// write replaces the record.
func (m *machine) write(r *machineRecord) error {
	b, err := json.MarshalIndent(r, "", "\t")
	if err != nil {
		return err
	}
	if len(b) > maxAllUsersFile {
		return errors.New("install: the record is too large")
	}
	return m.replace(m.path(allUsersRecord), b)
}

// replace writes a file beside name and renames it into place.
func (m *machine) replace(name string, b []byte) error {
	tmp := filepath.Join(filepath.Dir(name), allUsersPrefix+"new-"+randomName())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err == nil {
		err = m.wait.rename(tmp, name)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func (m *machine) installation(r *machineRecord) *Installation {
	return &Installation{ID: r.ID, Version: r.Version, Dir: m.dir, Target: m.target,
		Installed: r.Installed, Partial: r.State != stateInstalled}
}

// FindAllUsers returns what InstallAllUsers installed for the program with
// this ID and name, or nil and no error when there is nothing. It needs no
// administrator rights. Installation.Running and DesktopShortcut are not
// set.
//
// Experimental: new in 1.3.
func FindAllUsers(id, name string) (*Installation, error) {
	m, err := newMachine(id, name)
	if err != nil {
		return nil, err
	}
	r, err := m.read()
	if r == nil || err != nil {
		return nil, err
	}
	return m.installation(r), nil
}

// InstallAllUsers installs a program for every user of a Windows computer:
// in Program Files\<Name>, with an entry in every user's Start menu and in
// "Installed apps", and the file types for all users. Installing again
// updates or repairs. app/install/setup uses it for the setup programs
// that app/build makes with WindowsInstallerOptions.AllUsers.
//
// It needs administrator rights (ErrNotElevated) and does not ask for them.
// The process must be one that a user without them cannot steer: see
// sys/elevate for what that takes, the environment and the source of Files
// above all. TEMP and TMP point into the install folder while it runs.
//
// Options.Program and Options.Uninstaller must be set. The uninstaller has
// to call UninstallAllUsers. Dir, DesktopShortcut, Command and KeepSource
// must not be set. A folder of that name that another program made gives
// ErrExists, and so does an entry in "Installed apps" or the Start menu.
//
// Experimental: new in 1.3.
func InstallAllUsers(ctx context.Context, opt *Options) (inst *Installation, err error) {
	if opt == nil {
		return nil, errors.New("install: nil Options")
	}
	a := &opt.App
	if err := checkApp(a); err != nil {
		return nil, err
	}
	if err := assoc.CheckAllUsers(a.Types); err != nil {
		return nil, err
	}
	m, err := newMachine(a.ID, a.Name)
	if err != nil {
		return nil, err
	}
	if !allUsersSys.elevated() {
		return nil, ErrNotElevated
	}
	if opt.Program == "" || opt.Uninstaller == "" {
		return nil, errors.New("install: InstallAllUsers needs Options.Program and Options.Uninstaller")
	}
	if opt.Dir != "" || opt.DesktopShortcut || opt.Command != "" || opt.KeepSource {
		return nil, errors.New("install: InstallAllUsers takes no Dir, DesktopShortcut, Command or KeepSource")
	}
	files, dirs, err := machineFiles(opt)
	if err != nil {
		return nil, err
	}
	if _, err := uninstallValues(a, opt, m.dir, m.target, 0, time.Time{}); err != nil {
		return nil, err
	}

	if err := allUsersSys.checkFolder(m.programFiles); err != nil {
		return nil, err
	}
	if err := allUsersSys.checkMenu(filepath.Dir(m.shortcut)); err != nil {
		return nil, err
	}
	old, err := m.read()
	if err != nil {
		return nil, err
	}
	if err := m.wait.mkdir(m.dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	recorded := false
	defer func() {
		if !recorded { // nothing is installed, now or before
			os.Remove(m.dir) // if it is empty
		}
	}()
	if err := allUsersSys.checkFolder(m.dir); err != nil {
		return nil, err
	}
	unlock, err := allUsersSys.lock(m.target)
	if err != nil {
		return nil, fmt.Errorf("install: another setup program or an update is at work: %w", err)
	}
	defer func() {
		unlock()
		if !recorded {
			os.Remove(allUsersSys.lockName(m.target))
		}
	}()
	// Again: it may have changed until the lock was held.
	if old, err = m.read(); err != nil {
		return nil, err
	}
	recorded = old != nil
	if opt.Confirm != nil {
		var now *Installation
		if old != nil {
			now = m.installation(old)
		}
		if err := opt.Confirm(now); err != nil {
			return nil, err
		}
	}
	if err := m.inTheWay(old, files, dirs); err != nil {
		return nil, err
	}
	// The folders that are there already: one that somebody opened to users
	// would hold programs that they can change.
	for _, d := range slices.Compact(slices.Sorted(slices.Values(slices.Concat(dirs, m.oldDirs(old))))) {
		if _, err := os.Lstat(m.path(d)); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err := allUsersSys.checkFolder(m.path(d)); err != nil {
			return nil, err
		}
	}

	// Everything is unpacked before anything is changed, so a damaged
	// setup program or a full disk leaves what is there.
	m.sweep(old)
	stage := m.path(allUsersPrefix + "new-" + randomName())
	if err := allUsersSys.mkdirPrivate(stage); err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	list, err := m.fileAccess()
	if err != nil {
		return nil, err
	}
	defer setTemp(stage)()
	for p, src := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := unpack(filepath.Join(stage, filepath.FromSlash(p)), opt.Files, src); err != nil {
			return nil, fmt.Errorf("install: %s: %w", p, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// From here on the record says "installing". ctx no longer counts: what
	// is left takes moments, and stopping would leave half of each version.
	rec := &machineRecord{Format: 1, State: stateInstalling, ID: a.ID, Name: a.Name, Version: a.Version,
		Installed: sys.now().UTC(), Shortcut: true, Uninstaller: opt.Uninstaller}
	names := slices.Sorted(maps.Keys(files))
	rec.Files, rec.Dirs = names, dirs
	if old != nil {
		rec.Files, rec.Dirs, rec.Types = addNames(names, old.Files), addNames(dirs, old.Dirs), old.Types
		rec.Version = old.Version // until the new program is there
	}
	if err := m.write(rec); err != nil {
		return nil, err
	}
	recorded = true
	for _, d := range dirs { // sorted, so parents come first
		if err := m.wait.mkdir(m.path(d), 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	program := a.Name + ".exe"
	for _, p := range names {
		if p != program {
			if err := m.place(filepath.Join(stage, filepath.FromSlash(p)), m.path(p), list); err != nil {
				return nil, err
			}
		}
	}
	// The program last: one that is there is complete.
	if err := m.place(filepath.Join(stage, program), m.target, list); err != nil {
		return nil, err
	}
	if rec.Version != a.Version {
		rec.Version = a.Version
		if err := m.write(rec); err != nil {
			return nil, err
		}
	}
	// The shell reads the program's details into the shortcut. It works in
	// the folder of the user who starts it.
	lnk, err := allUsersSys.shortcut(shortcutFor(a, `%USERPROFILE%`, m.target))
	if err != nil {
		return nil, fmt.Errorf("install: making the shortcut: %w", err)
	}
	if err := m.replace(m.shortcut, lnk); err != nil {
		return nil, err
	}

	app := assoc.App{ID: a.ID, Name: a.Name, Exec: []string{m.target}}
	if !emptyTypes(rec.Types) && !sameTypes(rec.Types, a.Types) {
		if err := allUsersSys.unregister(ctx, app); err != nil {
			return nil, err
		}
		rec.Types = nil
	}
	if !emptyTypes(&a.Types) {
		// Recorded first: a registration that stops half way is removed.
		n := normTypes(a.Types)
		rec.Types = &n
		if err := m.write(rec); err != nil {
			return nil, err
		}
		if err := allUsersSys.register(ctx, app, a.Types); err != nil {
			return nil, err
		}
	}

	var size int64
	for _, p := range names {
		if fi, err := os.Lstat(m.path(p)); err == nil {
			size += fi.Size()
		}
	}
	vals, err := uninstallValues(a, opt, m.dir, m.target, size, sys.now())
	if err != nil {
		return nil, err
	}
	if err := allUsersSys.setValues(uninstallKey(a.ID), vals, emptyValues(vals)); err != nil {
		return nil, fmt.Errorf(`install: registry HKLM\%s: %w`, uninstallKey(a.ID), err)
	}

	// What only the old version had. One that is still in use stays until
	// the next restart, and one that cannot even be moved stays recorded, for
	// the next install or uninstall.
	if old != nil {
		keep := map[string]bool{}
		for _, p := range slices.Concat(names, dirs) {
			keep[foldName(p)] = true
		}
		gone := func(p string) bool { return !keep[foldName(p)] }
		rec.Files = slices.Concat(names, m.removeFiles(filterNames(old.Files, gone)))
		rec.Dirs = slices.Sorted(slices.Values(slices.Concat(dirs, m.removeDirs(filterNames(old.Dirs, gone)))))
	}
	rec.State = stateInstalled
	if err := m.write(rec); err != nil {
		return nil, err
	}
	allUsersSys.changed()
	return m.installation(rec), nil
}

func (m *machine) oldDirs(old *machineRecord) []string {
	if old == nil {
		return nil
	}
	return old.Dirs
}

func randomName() string {
	var b [6]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// setTemp points the process's temporary folder at dir until the function
// it returns is called.
func setTemp(dir string) (restore func()) {
	var undo []func()
	for _, k := range []string{"TEMP", "TMP"} {
		if v, ok := os.LookupEnv(k); ok {
			undo = append(undo, func() { os.Setenv(k, v) })
		} else {
			undo = append(undo, func() { os.Unsetenv(k) })
		}
		os.Setenv(k, dir)
	}
	return func() {
		for _, f := range undo {
			f()
		}
	}
}

// machineFiles lists what an install writes: where each file goes and
// which one of Options.Files it is, and the folders, sorted.
func machineFiles(opt *Options) (files map[string]string, dirs []string, err error) {
	program := opt.App.Name + ".exe"
	if err := checkWindowsFiles(opt.Files, program, opt.Program, opt.Uninstaller); err != nil {
		return nil, nil, err
	}
	files = map[string]string{program: opt.Program}
	err = fs.WalkDir(opt.Files, ".", func(p string, de fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case !de.Type().IsRegular() || p == opt.Program:
			return nil // the folder of a file is made for it
		}
		if err := checkMachineName(p); err != nil {
			return err
		}
		files[p] = p
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("install: Options.Files: %w", err)
	}
	set := map[string]bool{}
	for p := range files {
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			set[d] = true
		}
	}
	return files, slices.Sorted(maps.Keys(set)), nil
}

// inTheWay refuses, before anything is changed, what this install would
// replace and did not write.
func (m *machine) inTheWay(old *machineRecord, files map[string]string, dirs []string) error {
	ours := map[string]bool{}
	if old != nil {
		for _, p := range old.Files {
			ours[foldName(p)] = true
		}
	}
	for p := range files {
		fi, err := os.Lstat(m.path(p))
		if err == nil && (!fi.Mode().IsRegular() || !ours[foldName(p)]) {
			return &errOccupied{m.path(p), "is in the way"}
		}
	}
	for _, d := range dirs {
		if fi, err := os.Lstat(m.path(d)); err == nil && !fi.IsDir() {
			return &errOccupied{m.path(d), "is in the way"}
		}
	}
	if fi, err := os.Lstat(m.shortcut); err == nil && (old == nil || !old.Shortcut || !fi.Mode().IsRegular()) {
		return &errOccupied{m.shortcut, "is in the way: another program has that name in the Start menu"}
	}
	if dir, found := allUsersSys.location(uninstallKey(m.id)); found && !samePathName(filepath.Clean(dir), m.dir) {
		return &errOccupied{cmp.Or(dir, `HKLM\`+uninstallKey(m.id)), "is an installation of this program that this setup program did not make: uninstall it first"}
	}
	return nil
}

func unpack(dst string, files fs.FS, src string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := files.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	return errors.Join(err, out.Close())
}

// fileAccess is the access list that a new file in the install folder gets.
func (m *machine) fileAccess() ([]byte, error) {
	name := m.path(allUsersPrefix + "new-" + randomName())
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, err
	}
	f.Close()
	defer os.Remove(name)
	return allUsersSys.accessList(name)
}

// place moves the staged file src to dst and gives it the access list. What
// is at dst goes away first: a program that runs from there cannot be
// replaced, only renamed. A user who has it open can make that wait. One who
// watches for src and opens it between the access list and the rename can
// make that wait too, with dst missing meanwhile; no way into dst comes from
// it, and the next setup program finishes what this one could not.
func (m *machine) place(src, dst string, list []byte) error {
	away := ""
	if _, err := os.Lstat(dst); err == nil {
		if err := m.wait.again(func() (err error) {
			away, err = m.moveAway(dst)
			return err
		}); err != nil {
			return err
		}
	}
	err := allUsersSys.setAccessList(src, list)
	if err == nil {
		err = m.wait.rename(src, dst)
	}
	switch {
	case away == "":
	case err != nil:
		err = errors.Join(err, m.wait.rename(away, dst))
	default:
		allUsersSys.removeLater(away)
	}
	return err
}

// moveAway gives a file in use a name of its own in Program Files, out of
// the install folder, which can then be removed.
func (m *machine) moveAway(name string) (away string, err error) {
	away = filepath.Join(m.programFiles, m.awayPrefix()+randomName())
	return away, os.Rename(name, away)
}

// removeFiles removes files of the record and returns the names of those
// that stayed.
func (m *machine) removeFiles(names []string) (left []string) {
	root, err := os.OpenRoot(m.dir)
	if err != nil {
		return names
	}
	defer root.Close()
	for _, n := range names {
		p := filepath.FromSlash(n)
		err := m.wait.again(func() error {
			err := root.Remove(p)
			if err == nil || errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			// A program that runs can be moved, not removed.
			if fi, serr := root.Lstat(p); serr == nil && fi.Mode().IsRegular() {
				away, merr := m.moveAway(filepath.Join(m.dir, p))
				if merr == nil {
					allUsersSys.removeLater(away)
					return nil
				}
				return merr
			}
			return err
		})
		if err != nil {
			left = append(left, n)
		}
	}
	return left
}

// removeDirs removes the folders that are empty, the deepest first, and
// returns the names of those that stayed.
func (m *machine) removeDirs(names []string) (left []string) {
	root, err := os.OpenRoot(m.dir)
	if err != nil {
		return names
	}
	defer root.Close()
	names = slices.Sorted(slices.Values(names))
	for _, d := range slices.Backward(names) {
		err := m.wait.again(func() error { return root.Remove(filepath.FromSlash(d)) })
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			left = append(left, d)
		}
	}
	return left
}

// sweep removes what earlier installs and updates left, where nothing uses
// it any more.
func (m *machine) sweep(old *machineRecord) {
	away := regexp.MustCompile(`^` + regexp.QuoteMeta(m.awayPrefix()) + `[0-9a-f]{12}$`)
	sweepNames(m.programFiles, away, os.Remove)
	sweepNames(m.dir, stageName, os.RemoveAll)
	sweepNames(m.dir, updateName, os.Remove)
	sweepNames(filepath.Dir(m.shortcut), stageName, os.Remove)
	if len(m.oldDirs(old)) == 0 {
		return
	}
	root, err := os.OpenRoot(m.dir)
	if err != nil {
		return
	}
	defer root.Close()
	for _, d := range old.Dirs { // through root: one may have become a link
		d = filepath.FromSlash(d)
		f, err := root.Open(d)
		if err != nil {
			continue
		}
		ents, _ := f.ReadDir(-1)
		f.Close()
		for _, e := range ents {
			if updateName.MatchString(e.Name()) {
				root.Remove(filepath.Join(d, e.Name()))
			}
		}
	}
}

func sweepNames(dir string, ours *regexp.Regexp, remove func(string) error) {
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if ours.MatchString(e.Name()) {
			remove(filepath.Join(dir, e.Name()))
		}
	}
}

// removeLast removes the uninstaller, unless it is "", and the record, both or
// neither. It returns the one that stayed.
func (m *machine) removeLast(uninstaller string) (left []string) {
	away, name := "", m.path(uninstaller)
	if uninstaller != "" {
		err := m.wait.again(func() (err error) {
			away, err = m.moveAway(name)
			return err
		})
		if errors.Is(err, fs.ErrNotExist) {
			away = ""
		} else if err != nil {
			return []string{name}
		}
	}
	if err := m.wait.remove(m.path(allUsersRecord)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		if away != "" {
			m.wait.rename(away, name)
		}
		return []string{m.path(allUsersRecord)}
	}
	if away != "" {
		allUsersSys.removeLater(away)
	}
	return nil
}

// addNames is a and those of b that are not in it.
func addNames(a, b []string) []string {
	have := map[string]bool{}
	for _, p := range a {
		have[foldName(p)] = true
	}
	return slices.Concat(a, filterNames(b, func(p string) bool { return !have[foldName(p)] }))
}

func filterNames(names []string, keep func(string) bool) []string {
	var out []string
	for _, p := range names {
		if keep(p) {
			out = append(out, p)
		}
	}
	return out
}

// UninstallAllUsers removes what InstallAllUsers installed for the program
// with this ID and name. It needs administrator rights (ErrNotElevated).
// id and name must be constants of the program that calls it. It looks for
// nothing but Program Files\<name>, and removes there what the record in
// that folder lists; files that are in use go at the next restart, the
// calling uninstaller among them. What the program registered at run time
// for each user (sys/notify, sys/autostart) stays.
//
// opt.OnUninstall runs first. Files that others put in the folder stay,
// and are listed in a *LeftoverError. So does a file of the program that
// somebody holds open so that it cannot be moved away. The program is then
// still installed in part (FindAllUsers says so): its uninstaller and its
// entry in "Installed apps" stay, to try again, and installing repairs it.
//
// Experimental: new in 1.3.
func UninstallAllUsers(ctx context.Context, id, name string, opt *UninstallOptions) error {
	m, err := newMachine(id, name)
	if err != nil {
		return err
	}
	if !allUsersSys.elevated() {
		return ErrNotElevated
	}
	if _, err := os.Lstat(m.dir); errors.Is(err, fs.ErrNotExist) {
		return ErrNotInstalled
	}
	if err := allUsersSys.checkFolder(m.dir); err != nil {
		return err
	}
	if r, err := m.read(); err != nil {
		return err
	} else if r == nil {
		return ErrNotInstalled
	}
	unlock, err := allUsersSys.lock(m.target)
	if err != nil {
		return fmt.Errorf("install: another setup program or an update is at work: %w", err)
	}
	unlock = sync.OnceFunc(unlock)
	defer unlock()
	r, err := m.read()
	if err != nil {
		return err
	}
	if r == nil {
		return ErrNotInstalled
	}
	if opt != nil && opt.OnUninstall != nil {
		if err := opt.OnUninstall(ctx); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// An uninstall that is cut off can be started again.
	r.State = stateInstalling
	if err := m.write(r); err != nil {
		return err
	}

	// A failure here does not stop the removal of files. Always: an app may
	// have registered more types than the record knows.
	errs := []error{allUsersSys.unregister(ctx, assoc.App{ID: r.ID, Name: r.Name})}
	m.sweep(r)
	last := r.uninstaller()
	var left []string
	for _, p := range m.removeFiles(filterNames(r.Files, func(p string) bool { return p != last })) {
		left = append(left, m.path(p))
	}
	if r.Shortcut {
		if err := m.wait.remove(m.shortcut); err != nil && !errors.Is(err, fs.ErrNotExist) {
			left = append(left, m.shortcut)
		}
	}
	m.removeDirs(r.Dirs)
	// Only when all of it is gone do the uninstaller, the record and the
	// entry go. Without them nothing could remove or repair what is left.
	if len(left) == 0 {
		left = m.removeLast(last)
	}
	if len(left) > 0 {
		allUsersSys.changed()
		return errors.Join(append(errs, &LeftoverError{Paths: left})...)
	}
	m.removeDirs(r.Dirs) // the uninstaller's
	if dir, found := allUsersSys.location(uninstallKey(m.id)); found && (dir == "" || samePathName(filepath.Clean(dir), m.dir)) {
		if err := allUsersSys.deleteKey(uninstallKey(m.id)); err != nil {
			errs = append(errs, fmt.Errorf(`install: registry HKLM\%s: %w`, uninstallKey(m.id), err))
		}
	}
	allUsersSys.changed()
	unlock()
	os.Remove(allUsersSys.lockName(m.target))
	if m.wait.remove(m.dir) != nil {
		ents, _ := os.ReadDir(m.dir)
		for _, e := range ents {
			if p := filepath.Join(m.dir, e.Name()); !slices.Contains(left, p) {
				left = append(left, p)
			}
		}
	}
	if len(left) > 0 {
		errs = append(errs, &LeftoverError{Paths: left})
	}
	return errors.Join(errs...)
}
