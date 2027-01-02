//go:build windows

package install

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"
	"unicode/utf8"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/assoc"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// winHost is what the Windows install reads from and writes to the
// system, so tests can point it at temporary folders and a test key.
type winHost struct {
	// folders returns the per-user program folder, the Start Menu
	// Programs folder and the Desktop.
	folders func() (programFiles, startMenu, desktop string, err error)
	// shortcut returns the bytes of a .lnk file written by the shell.
	shortcut  func(s shortcut) ([]byte, error)
	setString func(key, name, value string) error
	setDWORD  func(key, name string, value uint32) error
	// deleteValue does nothing when there is no such value.
	deleteValue func(key, name string) error
	deleteKey   func(key string) error
	tempDir     func() string
}

var winSys = winHost{
	folders:   knownFolders,
	shortcut:  shellLink,
	setString: func(k, n, v string) error { return win32.RegSetString(win32.HKEY_CURRENT_USER, k, n, v) },
	setDWORD:  func(k, n string, v uint32) error { return win32.RegSetDWORD(win32.HKEY_CURRENT_USER, k, n, v) },
	deleteValue: func(k, n string) error {
		err := win32.RegDeleteValue(win32.HKEY_CURRENT_USER, k, n)
		if errors.Is(err, syscall.Errno(win32.ERROR_FILE_NOT_FOUND)) {
			return nil
		}
		return err
	},
	deleteKey: deleteUninstallKey,
	tempDir:   os.TempDir,
}

func init() {
	replaceFile = replaceAside
	moveRunning = moveToTemp
	inUse = func(err error) bool { return errors.Is(err, syscall.Errno(32)) } // ERROR_SHARING_VIOLATION
	held = func(err error) bool {
		return inUse(err) || errors.Is(err, syscall.Errno(5)) // ERROR_ACCESS_DENIED
	}
	ansiText = fromANSI
	remoteDrive = func(p string) bool {
		root, err := syscall.UTF16PtrFromString(p[:3])
		if err != nil {
			return true
		}
		t, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(root)))
		return t == 4 // DRIVE_REMOTE: a mapped network drive
	}
}

var procGetDriveTypeW = kernel32.Proc("GetDriveTypeW")

var (
	kernel32                = win32.NewDLL("kernel32.dll")
	procMultiByteToWideChar = kernel32.Proc("MultiByteToWideChar")
	procGetACP              = kernel32.Proc("GetACP")
	procGetLocaleInfoW      = kernel32.Proc("GetLocaleInfoW")
)

// fromANSI decodes text that the shell wrote in the ANSI code page. In a
// program whose manifest makes that page UTF-8 (app/build's does), the
// shell's own is still the system's, so text that is not UTF-8 is read
// in that one.
func fromANSI(b []byte) string {
	acp, _, _ := procGetACP.Call()
	if acp == cpUTF8 {
		if utf8.Valid(b) {
			return string(b)
		}
		const systemDefault, ansiCodePage, returnNumber = 0x800, 0x1004, 0x20000000
		var cp uint32
		if n, _, _ := procGetLocaleInfoW.Call(systemDefault, ansiCodePage|returnNumber, uintptr(unsafe.Pointer(&cp)), 2); n != 0 {
			acp = uintptr(cp)
		}
	}
	return decodeCodePage(acp, b)
}

const cpUTF8 = 65001

func decodeCodePage(cp uintptr, b []byte) string {
	if len(b) == 0 {
		return ""
	}
	u := make([]uint16, len(b)) // never more units than bytes
	n, _, _ := procMultiByteToWideChar.Call(cp, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)))
	return syscall.UTF16ToString(u[:n])
}

func knownFolders() (programFiles, startMenu, desktop string, err error) {
	get := func(id *win32.GUID) string {
		if err != nil {
			return ""
		}
		var p string
		p, err = win32.SHGetKnownFolderPath(id, win32.KF_FLAG_DONT_VERIFY)
		return p
	}
	programFiles = get(&win32.FOLDERID_UserProgramFiles)
	startMenu = get(&win32.FOLDERID_Programs)
	desktop = get(&win32.FOLDERID_Desktop)
	if err != nil {
		return "", "", "", fmt.Errorf("install: finding the user's folders: %w", err)
	}
	return programFiles, startMenu, desktop, nil
}

// platformRoots returns the default install folder
// (%LOCALAPPDATA%\Programs\<Name>) and the Start Menu and Desktop.
func platformRoots(d *dirs.Dirs, id, name string) (*folders, error) {
	pf, sm, desk, err := winSys.folders()
	if err != nil {
		return nil, err
	}
	return windowsFolders(pf, sm, desk, name)
}

func install(ctx context.Context, opt *Options) (*Installation, error) {
	a := &opt.App
	// The program comes from Options.Files (a setup program) or is the
	// running one.
	var src string
	if opt.Program == "" {
		var err error
		if src, _, err = sys.source(); err != nil {
			return nil, fmt.Errorf("install: finding the running program: %w", err)
		}
		if managedWindows(src, []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramW6432")}) {
			return nil, fmt.Errorf("%w (runs from %s)", ErrManaged, src)
		}
	}
	d := sys.dirs()
	pf, err := platformRoots(d, a.ID, a.Name)
	if err != nil {
		return nil, err
	}
	j, err := newJob(ctx, opt, d, pf.def, a.Name+".exe")
	if err != nil {
		return nil, err
	}
	// Registering on Windows never changes the user's default app
	// (UserChoice wins), so a reinstall always registers: that repairs
	// classes a cleaner removed.
	j.types.register = !emptyTypes(&a.Types)
	w, rec, dir, target := j.w, j.rec, j.dir, j.target
	startLnk := filepath.Join(pf.others[0], shortcutName(a))
	deskLnk := filepath.Join(pf.others[1], shortcutName(a))

	openProgram := func() (io.ReadCloser, error) {
		if opt.Program != "" {
			return opt.Files.Open(opt.Program)
		}
		return os.Open(src)
	}
	// The running program may be in its place already.
	inPlace := opt.Program == "" && samePath(src, target)

	// Refuse before writing anything (SR0 M3). Each write checks again.
	if !inPlace {
		sum := func() (string, error) {
			f, err := openProgram()
			if err != nil {
				return "", err
			}
			defer f.Close()
			return hashReader(f)
		}
		if err := w.check(target, sum); err != nil {
			return nil, err
		}
	}
	if err := w.check(startLnk, nil); err != nil {
		return nil, err
	}
	if opt.DesktopShortcut {
		if err := w.check(deskLnk, nil); err != nil {
			return nil, err
		}
	}
	if err := j.checkFiles(); err != nil {
		return nil, err
	}
	sweepTemp(d)
	j.sweepAside()
	if _, err := uninstallValues(a, opt, dir, target, 0, sys.now()); err != nil {
		return nil, err
	}
	if err := w.save(); err != nil {
		return nil, err
	}

	if err := w.mkdirAll(dir); err != nil {
		return nil, err
	}
	if err := j.copyFiles(); err != nil {
		return nil, err
	}
	if err := j.step(); err != nil {
		return nil, err
	}
	// The program last, so a stopped install leaves no program that
	// looks installed. Windows always copies: the downloaded copy runs.
	if !inPlace {
		f, err := openProgram()
		if err != nil {
			return nil, fmt.Errorf("install: copying the program: %w", err)
		}
		err = w.writeFile(target, f, 0o755)
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("install: copying the program: %w", err)
		}
	} else if _, ok := rec.entry(target); !ok {
		if err := w.plan(target); err != nil {
			return nil, err
		}
		if err := w.rehash(target); err != nil {
			return nil, err
		}
	}
	if err := j.step(); err != nil {
		return nil, err
	}
	// The shell reads the program's details into the shortcut, so it is
	// made once the program is in place.
	lnk, err := winSys.shortcut(shortcutFor(a, d.Home(), target))
	if err != nil {
		return nil, fmt.Errorf("install: making the shortcut: %w", err)
	}
	if err := w.writeFile(startLnk, bytes.NewReader(lnk), 0o644); err != nil {
		return nil, err
	}
	if opt.DesktopShortcut {
		if err := w.writeFile(deskLnk, bytes.NewReader(lnk), 0o644); err != nil {
			return nil, err
		}
	} else if e, ok := rec.entry(deskLnk); ok {
		// An earlier install made one; this one was asked not to.
		if w.roots.removeEntry(e) {
			rec.Files = slices.DeleteFunc(rec.Files, func(x entry) bool { return x.Path == deskLnk })
			if err := w.save(); err != nil {
				return nil, err
			}
		}
	}

	app := assoc.App{ID: a.ID, Name: a.Name, Exec: []string{target}}
	if err := unregisterOld(ctx, w, j.types, app); err != nil {
		return nil, err
	}
	if err := registerNew(ctx, w, j.types, app, a.Types); err != nil {
		return nil, err
	}

	// The "Installed apps" entry, recorded before it is written.
	key := uninstallKey(a.ID)
	if !slices.Contains(rec.Registry, key) {
		rec.Registry = append(rec.Registry, key)
		if err := w.save(); err != nil {
			return nil, err
		}
	}
	vals, err := uninstallValues(a, opt, dir, target, installedSize(rec), sys.now())
	if err != nil {
		return nil, err
	}
	for _, v := range vals {
		if v.isDW {
			err = winSys.setDWORD(key, v.name, v.dword)
		} else {
			err = winSys.setString(key, v.name, v.str)
		}
		if err != nil {
			return nil, fmt.Errorf(`install: registry HKCU\%s: %w`, key, err)
		}
	}
	for _, name := range emptyValues(vals) {
		if err := winSys.deleteValue(key, name); err != nil {
			return nil, fmt.Errorf(`install: registry HKCU\%s: %w`, key, err)
		}
	}
	// Now that the entry names the new uninstaller.
	before := installedSize(rec)
	if err := j.removeOld(target); err != nil {
		return nil, err
	}
	if size := installedSize(rec); size != before {
		if err := winSys.setDWORD(key, "EstimatedSize", sizeKB(size)); err != nil {
			return nil, fmt.Errorf(`install: registry HKCU\%s: %w`, key, err)
		}
	}
	win32.SHChangeNotify(win32.SHCNE_ASSOCCHANGED, win32.SHCNF_IDLIST, 0, 0)
	return j.finish()
}

// installedSize adds up the files the record lists in the install folder.
func installedSize(r *record) int64 {
	var n int64
	for _, e := range r.Files {
		if within(e.Path, r.Dir) {
			if fi, err := os.Lstat(e.Path); err == nil && fi.Mode().IsRegular() {
				n += fi.Size()
			}
		}
	}
	return n
}

func uninstall(ctx context.Context, d *dirs.Dirs, r *record) error {
	sweepTemp(d)
	rs, err := r.roots(d)
	if err != nil {
		return err
	}
	// Windows cannot remove a folder that is a process's working folder:
	// leave the install folder if this process works in it.
	if wd, err := os.Getwd(); err == nil && (samePathName(wd, r.Dir) || within(wd, r.Dir)) {
		os.Chdir(filepath.Dir(r.Dir))
	}
	// Always: the program may have registered types at run time. A
	// failure here does not stop the removal of files.
	assocErr := assocSys.unregister(ctx, assoc.App{ID: r.ID, Name: r.Name})
	// First: an old version that still runs is moved away, and its entry
	// is then no leftover.
	left := rs.removeUpdateFiles()
	for i := len(r.Files) - 1; i >= 0; i-- {
		if !rs.removeEntry(r.Files[i]) {
			left = append(left, r.Files[i].Path)
		}
	}
	left = append(left, rs.stranded...)
	left = append(left, rs.removeDirs(r.Dirs)...)
	// Only the entry for this ID, whatever the record lists (SR0 I9).
	var regErr error
	if err := winSys.deleteKey(uninstallKey(r.ID)); err != nil && !errors.Is(err, syscall.Errno(win32.ERROR_FILE_NOT_FOUND)) {
		regErr = fmt.Errorf(`install: registry HKCU\%s: %w`, uninstallKey(r.ID), err)
	}
	if err := r.remove(d); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(left) > 0 {
		return errors.Join(assocErr, regErr, &LeftoverError{Paths: left})
	}
	return errors.Join(assocErr, regErr)
}

// deleteUninstallKey removes the values Install writes and then the key
// itself if no other value is left in it. It never deletes a tree: if the
// key were a registry link, RegDeleteTree would empty the tree it points
// to.
func deleteUninstallKey(key string) error {
	// One handle, opened level by level without following registry
	// links; a link on the path is left in place (ErrRegLink).
	return win32.RegDeleteKeyNoLink(win32.HKEY_CURRENT_USER, key, uninstallValueNames)
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// replaceAside moves tmp to path. When path is a running program (or a
// DLL in use), Windows refuses to replace it but lets it be renamed: it
// moves to ".<name>.old-<hex>" beside it first, the name app/update uses
// for the same purpose. When it cannot be removed then (it is still in
// use), the record lists it as planned, so Uninstall removes it in the
// default folder and reports it in an Options.Dir folder.
func replaceAside(w *writer, tmp, path string) error {
	err := os.Rename(tmp, path)
	if err == nil {
		return nil
	}
	fi, lerr := os.Lstat(path)
	if lerr != nil || !fi.Mode().IsRegular() {
		return err
	}
	aside := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".old-"+randomHex(6))
	if perr := w.plan(aside); perr != nil {
		return perr
	}
	forget := func() error {
		w.rec.Files = slices.DeleteFunc(w.rec.Files, func(e entry) bool { return e.Path == aside })
		return w.save()
	}
	if os.Rename(path, aside) != nil {
		forget()
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Rename(aside, path)
		forget()
		return err
	}
	if os.Remove(aside) == nil { // nothing had it open after all
		return forget()
	}
	return nil
}

// tempName matches the names moveToTemp gives.
var tempName = regexp.MustCompile(`^radlib-uninstall-[0-9a-f]{16}\.exe$`)

// asideName matches the names replaceAside gives.
var asideName = regexp.MustCompile(`^\..+\.old-[0-9a-f]{12}$`)

// awayDirs are the folders moveToTemp uses: Temp and, when that is on
// another volume, the records folder.
func awayDirs(d *dirs.Dirs) []string {
	var out []string
	for _, p := range []string{winSys.tempDir(), recordDir(d)} {
		if p != "" && filepath.IsAbs(p) {
			out = append(out, p)
		}
	}
	return out
}

// sweepTemp removes the programs that earlier uninstalls, of any app
// that uses this package, left in Temp or the records folder: regular
// files with a name moveToTemp gives, never through a link. One that
// still runs cannot be removed and stays for the next time.
func sweepTemp(d *dirs.Dirs) {
	for _, dir := range awayDirs(d) {
		sweepDir(dir, tempName.MatchString)
	}
}

// sweepAside removes the old versions that updates over a running program
// moved aside in the default install folder (see replaceAside), and
// forgets them.
func (j *job) sweepAside() {
	if j.w.roots.custom {
		return
	}
	if fi, err := os.Lstat(j.dir); err != nil || !fi.IsDir() {
		return
	}
	sweepDir(j.dir, asideName.MatchString)
	j.rec.Files = slices.DeleteFunc(j.rec.Files, func(e entry) bool {
		if !within(e.Path, j.dir) || !asideName.MatchString(filepath.Base(e.Path)) {
			return false
		}
		_, err := os.Lstat(e.Path)
		return errors.Is(err, fs.ErrNotExist)
	})
}

func sweepDir(tmp string, ours func(name string) bool) {
	root, err := os.OpenRoot(tmp)
	if err != nil {
		return
	}
	defer root.Close()
	f, err := root.Open(".")
	if err != nil {
		return
	}
	defer f.Close()
	names, _ := f.Readdirnames(-1)
	for _, n := range names {
		if !ours(n) {
			continue
		}
		if fi, err := root.Lstat(n); err == nil && fi.Mode().IsRegular() {
			root.Remove(n)
		}
	}
}

// moveToTemp moves the running program out of its folder during an
// uninstall (SR0 M4): Windows does not let a running program be
// deleted, but a rename on the same volume works. It goes to
// %TEMP%\radlib-uninstall-<hex>.exe and stays there until Temp is
// cleaned or this package installs or uninstalls something (sweepTemp).
// When Temp is on another volume it goes to the records folder in
// %LOCALAPPDATA% instead, under the same kind of name; when that fails
// too, the program stays (LeftoverError).
func moveToTemp(root *os.Root, dir, rel string) error {
	fi, err := root.Lstat(rel)
	if err != nil || !fi.Mode().IsRegular() {
		return errors.New("install: not a file")
	}
	// os.Root cannot move a file out of its folder, so the rename goes by
	// path. If a folder on that path was swapped in the meantime (a
	// junction), the file moved is not the one the root showed: move it
	// back and give up. A swap between the checks and the rename is
	// still possible; it takes a program running as the same user, which
	// could move the file itself.
	src := filepath.Join(dir, rel)
	pre, err := os.Lstat(src)
	if err != nil || !os.SameFile(fi, pre) {
		return errors.New("install: the program changed while moving it")
	}
	var dst string
	err = errors.New("install: no temporary folder")
	for _, tmp := range awayDirs(sys.dirs()) {
		dst = filepath.Join(tmp, "radlib-uninstall-"+randomHex(8)+".exe")
		if err = os.Rename(src, dst); err == nil {
			break
		}
	}
	if err != nil {
		return err
	}
	if moved, err := os.Lstat(dst); err != nil || !os.SameFile(pre, moved) {
		if err := os.Rename(dst, src); err != nil {
			return &strandedError{path: dst, err: fmt.Errorf("install: a file changed while moving the program, and moving it back to %s failed: %w", src, err)}
		}
		return errors.New("install: the program changed while moving it")
	}
	return nil
}

func relaunch(target string, args []string) error {
	cmd := exec.Command(target, args...)
	// Not the install folder (see shortcutFor).
	if h := sys.dirs().Home(); h != "" {
		cmd.Dir = h
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000200} // CREATE_NEW_PROCESS_GROUP
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
