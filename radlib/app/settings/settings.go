// Package settings keeps an application's settings in a Go struct and in
// a TOML file in the user's configuration folder: typed, layered, saved
// safely, and kept in step with the file when it changes outside the
// program.
//
//	type Prefs struct {
//		Theme    string `toml:"theme"`
//		FontSize int    `toml:"font-size"`
//		Window   struct {
//			Width, Height int
//		} `toml:"window"`
//	}
//
//	app := dirs.Default().AppID("org.example.Notes", "notes")
//	st, err := settings.Open(app, Prefs{Theme: "light", FontSize: 12}, &settings.Options{Watch: true})
//	if st == nil {
//		log.Fatal(err)
//	}
//	defer st.Close() // also when err != nil
//	switch {
//	case errors.Is(err, settings.ErrNewerVersion):
//		showWarning("settings are from a newer version and will not be saved")
//	case err != nil: // a *CorruptError: st holds what could be read
//		showWarning(err)
//	}
//	st.OnChange(func(old, new Prefs) { applyTheme(new.Theme) })
//	st.Update(func(p *Prefs) { p.FontSize = 14 }) // saved shortly after
//
// # Layers
//
// The value a program sees is built from these layers, each one over the
// one before: the defaults passed to Open; the system-wide files
// (on Linux $XDG_CONFIG_DIRS/<app>/settings.toml, usually /etc/xdg); the
// user's file (dirs.App.ConfigFile, so ~/.config/<app>/settings.toml,
// ~/Library/Application Support/<app>/settings.toml or
// %AppData%\<app>\settings.toml); and, when Options.EnvPrefix is set,
// environment variables. A layer sets only the keys it names: a table
// (nested struct or map) merges key by key, an array replaces the whole
// value. Since a layer cannot remove a map key that a lower one set, keep
// open-ended lists in slices. For the same reason a pointer or a map set
// by a lower layer cannot be cleared (made nil) by a higher one: TOML has
// no null, and a missing key means "not set here". Nor can a field with
// omitempty go back to its zero value over another one below.
//
// Only the user's file is ever written, and only with what the program
// changed: Update records the keys whose value moved, and a save writes
// those keys into the file as it is on disk at that moment (read under
// the lock), leaving every other key, including ones this version of the
// program does not know, as it found them. A key set back to the value
// of the layers below it (defaults and system files) is removed from the
// file, so the user file holds only the user's choices, and a changed
// default in a later release reaches users who never touched it. Values
// that came from the environment are not written unless the program
// changed them.
//
// # Format
//
// The file is TOML (encoding/toml): people edit settings files by hand,
// and TOML has comments, needs no quoting of keys and is what radui apps
// already used. Struct fields follow encoding/toml's tags. A save
// rewrites the file from its keys, so comments and the order of keys in a
// hand-edited file are not kept.
//
// # Saving and other processes
//
// Update saves after Options.SaveDelay (half a second unless set), so a
// slider dragged across fifty values writes once; Save writes at once and
// Close writes what is pending. Every save replaces the file atomically
// (sys/atomicfile, mode 0600), so a crash leaves the old or the new file,
// never half of one, and is made under an exclusive sys/flock lock on
// "<file>.lock" beside it, so two processes of the program (or the
// program and a tray helper) never lose each other's changes.
//
// With Options.Watch, the store watches the folder (sys/fswatch) and
// reloads when the file changes outside the program, whether by hand or
// by another instance, and calls the OnChange functions. A file that does
// not parse while being edited is reported to Options.OnError and the
// current values are kept.
//
// # Versions
//
// When Options.Version is above zero, the file carries the top-level key
// "settings-version". A file with a lower version (a missing key is
// version 0) is passed to Options.Migrate one step at a time before it is
// decoded; the next save writes the new version. A file written by a
// newer version of the program is read as well as it can be (unknown keys
// are ignored), but never written: Open returns the store with
// ErrNewerVersion and saves fail with it, so the newer program's file is
// not damaged. The key is reserved: it is never decoded into T, and Open
// refuses defaults that contain it.
//
// # Damaged files
//
// A user file that does not parse, is larger than MaxFileSize, or does
// not decode into the struct is renamed to "<file>.corrupt" (replacing an
// older one) and the store starts from the other layers; Open returns the
// usable store with a *CorruptError, which matches ErrCorrupt, for the
// program to show. A damaged system file or environment variable is left
// out and reported the same way, without renaming anything.
//
// Only Open moves a file aside. A user file that is damaged later (seen by
// the watcher, Reload or a save) may be half-way through a hand edit, so
// it is left alone: the error is reported, the current values are kept and
// pending changes stay pending until a save finds the file usable again.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// Tested on Linux, including two stores on one file and reloads through fswatch.
// The Windows and macOS paths (LockFileEx, ReadDirectoryChangesW and
// FSEvents/kqueue through sys/flock and sys/fswatch) are tested on GitHub's
// machines. The macOS ones have also passed on a real Mac (Apple silicon,
// macOS 27), the Windows ones not on a real PC.
package settings

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/toml"
	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radlib/sys/flock"
	"git.radon.win/radon/radgo/radlib/sys/fswatch"
)

// DefaultFile is the name of the settings file in the application's
// configuration folders.
const DefaultFile = "settings.toml"

// MaxFileSize is the largest settings file read; a larger one is treated
// as damaged.
const MaxFileSize = 1 << 20

// versionKey is the top-level key that holds Options.Version.
const versionKey = "settings-version"

const defaultSaveDelay = 500 * time.Millisecond

// reloadDelay groups the several events of one outside save.
const reloadDelay = 100 * time.Millisecond

// Errors.
var (
	// ErrCorrupt is matched by a *CorruptError: a settings file could not
	// be used.
	ErrCorrupt = errors.New("settings: damaged settings file")
	// ErrNewerVersion is returned when the user's file was written by a
	// newer version of the program (a higher Options.Version). The store
	// reads it but does not write it.
	ErrNewerVersion = errors.New("settings: file is from a newer version of the program")
	// ErrClosed is returned by methods of a closed Store.
	ErrClosed = errors.New("settings: store is closed")
)

// CorruptError reports a settings file, or an environment variable, that
// could not be used. It matches ErrCorrupt.
type CorruptError struct {
	// Path is the file, or "$NAME" for an environment variable.
	Path string
	// Backup is where the damaged user file was moved, or "" if it was
	// left in place.
	Backup string
	// Err is what was wrong with it.
	Err error
}

// Error names the file, the problem and where the file was moved.
func (e *CorruptError) Error() string {
	s := "settings: cannot use " + e.Path + ": " + e.Err.Error()
	if e.Backup != "" {
		s += " (kept as " + e.Backup + ")"
	}
	return s
}

// Unwrap returns the underlying error.
func (e *CorruptError) Unwrap() error { return e.Err }

// Is reports whether target is ErrCorrupt.
func (e *CorruptError) Is(target error) bool { return target == ErrCorrupt }

// Options configure Open. A nil *Options means all defaults.
type Options struct {
	// Path is the user's settings file. Empty means DefaultFile in the
	// application's configuration folder (dirs.App.ConfigFile).
	Path string

	// System lists the system-wide files, least important first. Nil
	// means the application's other configuration folders
	// (dirs.App.ConfigPaths after the first), unless Path is set; use an
	// empty, non-nil slice for none.
	System []string

	// EnvPrefix, when set, lets environment variables override settings:
	// the variable for the key font-size in table window with prefix
	// "NOTES" is NOTES_WINDOW_FONT_SIZE (upper case, every character
	// other than a letter or digit made "_"). Only keys present in the
	// defaults are looked up, and an empty variable counts as not set. A
	// variable for a string is taken as it is;
	// any other is read as a TOML value ("12", "true", "[1, 2]").
	EnvPrefix string

	// Getenv reads environment variables; nil means os.Getenv.
	Getenv func(string) string

	// Version is the settings schema version this program writes; zero
	// means the file carries no version.
	Version int

	// Migrate is called for a file whose version is below Version, once
	// for each step: with from = the file's version, then from+1, up to
	// Version-1. It changes doc, the parsed file (tables are
	// map[string]any), in place so that it reads as version from+1. An
	// error makes the file count as damaged. Nil leaves old files as
	// they are.
	Migrate func(doc map[string]any, from int) error

	// SaveDelay is how long Update waits for more changes before saving.
	// Zero means half a second; a negative value makes Update save
	// before it returns.
	SaveDelay time.Duration

	// Watch reloads the settings when the user's file changes outside
	// this store, through sys/fswatch on its folder (which Open then
	// creates).
	Watch bool

	// OnError receives errors met in the background: a delayed save that
	// failed (for example on a damaged file, ErrCorrupt), a reload after
	// an outside change, and changes dropped because the file became
	// newer (ErrNewerVersion). It is called on the goroutine that
	// calls the OnChange functions, in order with them. Nil drops them.
	OnError func(error)
}

// Store holds the settings of type T, which must be a struct (or a map
// with string keys) that encoding/toml can encode. Its methods are safe
// for concurrent use.
type Store[T any] struct {
	path     string
	lockPath string
	system   []string
	opts     Options
	getenv   func(string) string

	mu       sync.Mutex
	closed   bool
	defaults T
	base     T              // defaults and system files
	baseMap  map[string]any // base, as a TOML document
	envDoc   map[string]any // values from the environment
	cur      T
	last     map[string]any // cur as last loaded or saved
	lastData []byte         // the user file as last read or written
	haveData bool
	newer    bool
	saveT    *time.Timer
	watcher  *fswatch.Watcher
	done     chan struct{}

	lmu       sync.Mutex
	listeners map[int]func(old, new T)
	nextID    int

	qmu    sync.Mutex
	queue  []func()
	qcond  *sync.Cond
	qclose bool
}

// Open loads the settings of app, with defaults as the bottom layer.
// With Options.Path set, app may be the zero dirs.App.
//
// When the user's file is damaged or newer, Open still returns a usable
// Store, holding what could be read, together with a *CorruptError or
// ErrNewerVersion; system-file and environment problems come back the
// same way (errors.Join when there are several). Any other error returns
// a nil Store. A non-nil Store must be closed, even when err is not nil.
//
// Inside a sys/elevate helper process Open returns an error and no Store:
// the helper runs with administrator rights and must not touch the
// user's files (new in 0.3).
func Open[T any](app dirs.App, defaults T, o *Options) (*Store[T], error) {
	if err := privilege.RefuseHelper("settings"); err != nil {
		return nil, err
	}
	s := &Store[T]{done: make(chan struct{}), listeners: map[int]func(old, new T){}}
	if o != nil {
		s.opts = *o
	}
	s.qcond = sync.NewCond(&s.qmu)
	s.getenv = s.opts.Getenv
	if s.getenv == nil {
		s.getenv = os.Getenv
	}
	s.path = s.opts.Path
	if s.path == "" {
		if reflect.ValueOf(app).IsZero() || app.ConfigDir() == "" {
			return nil, errors.New("settings: no configuration folder for the application and no Options.Path")
		}
		s.path = app.ConfigFile(DefaultFile)
	}
	s.lockPath = s.path + ".lock"
	if s.opts.System != nil {
		s.system = s.opts.System
	} else if s.opts.Path == "" { // app is usable: checked above
		if p := app.ConfigPaths(DefaultFile); len(p) > 1 {
			s.system = slices.Clone(p[1:])
			slices.Reverse(s.system)
		}
	}
	s.defaults = deepCopy(defaults)
	dm, err := toMap(s.defaults)
	if err != nil {
		return nil, fmt.Errorf("settings: defaults cannot be written as TOML: %w", err)
	}
	if _, ok := dm[versionKey]; ok && s.opts.Version > 0 {
		return nil, fmt.Errorf("settings: defaults use the reserved key %q", versionKey)
	}

	s.mu.Lock()
	warn, err := s.loadAllLocked(true)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if s.opts.Watch {
		if err := s.startWatch(); err != nil {
			return nil, err
		}
	}
	go s.deliver()
	return s, warn
}

// Path returns the user's settings file.
func (s *Store[T]) Path() string { return s.path }

// Get returns a copy of the current settings; changing it does not
// change the store.
func (s *Store[T]) Get() T {
	s.mu.Lock()
	defer s.mu.Unlock()
	return deepCopy(s.cur)
}

// Update calls fn with a copy of the settings and makes the result
// current, calls the OnChange functions if anything changed and saves
// after Options.SaveDelay. If the result cannot be encoded as TOML (for
// example a string that is not UTF-8), nothing changes and the error is
// returned. With a negative SaveDelay the save error is returned too.
//
// fn must not call the store's methods: it runs with the store locked,
// so doing so deadlocks.
func (s *Store[T]) Update(fn func(*T)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	v := deepCopy(s.cur)
	fn(&v)
	nm, err := toMap(v)
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	om, _ := toMap(s.cur)
	if reflect.DeepEqual(om, nm) {
		return nil
	}
	old := s.cur
	s.cur = v
	s.notifyLocked(old, v)
	if s.opts.SaveDelay < 0 {
		return s.saveLocked()
	}
	d := s.opts.SaveDelay
	if d == 0 {
		d = defaultSaveDelay
	}
	if s.saveT == nil {
		s.saveT = time.AfterFunc(d, s.backgroundSave)
	} else {
		s.saveT.Reset(d)
	}
	return nil
}

// Save writes pending changes now. It does nothing if nothing changed.
func (s *Store[T]) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	return s.saveLocked()
}

// Reload reads the system files, the user's file and the environment
// again, first saving pending changes, and calls the OnChange functions
// if the settings changed. A damaged user file is reported and left in
// place, and the current values are kept.
func (s *Store[T]) Reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if err := s.saveLocked(); err != nil && !errors.Is(err, ErrNewerVersion) {
		return err
	}
	warn, err := s.loadAllLocked(false)
	if err != nil {
		return err
	}
	return warn
}

// OnChange registers fn to be called with the old and new settings after
// every change, from Update or from the file. Calls are made one at a
// time, in order, on a goroutine of the store, so fn may call the
// store's methods. The returned function unregisters fn.
func (s *Store[T]) OnChange(fn func(old, new T)) (remove func()) {
	s.lmu.Lock()
	id := s.nextID
	s.nextID++
	s.listeners[id] = fn
	s.lmu.Unlock()
	return func() {
		s.lmu.Lock()
		delete(s.listeners, id)
		s.lmu.Unlock()
	}
}

// Close saves pending changes, stops watching and releases the store.
// Change notifications already queued are still delivered.
func (s *Store[T]) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	err := s.saveLocked()
	if errors.Is(err, ErrNewerVersion) {
		err = nil
	}
	s.closed = true
	if s.saveT != nil {
		s.saveT.Stop()
	}
	w := s.watcher
	close(s.done)
	s.mu.Unlock()
	if w != nil {
		w.Close()
	}
	s.qmu.Lock()
	s.qclose = true
	s.qcond.Signal()
	s.qmu.Unlock()
	return err
}

// report queues err for Options.OnError, so that it is called without
// the store's lock held and in order with change notifications.
func (s *Store[T]) report(err error) {
	if err != nil && s.opts.OnError != nil {
		s.push(func() { s.opts.OnError(err) })
	}
}

func (s *Store[T]) push(f func()) {
	s.qmu.Lock()
	s.queue = append(s.queue, f)
	s.qcond.Signal()
	s.qmu.Unlock()
}

func (s *Store[T]) backgroundSave() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.report(s.saveLocked())
}

// notifyLocked queues a change notification; s.mu is held, so the
// queue keeps the order of changes.
func (s *Store[T]) notifyLocked(old, new T) {
	old, new = deepCopy(old), deepCopy(new)
	s.push(func() {
		s.lmu.Lock()
		ids := make([]int, 0, len(s.listeners))
		for id := range s.listeners {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		fns := make([]func(old, new T), len(ids))
		for i, id := range ids {
			fns[i] = s.listeners[id]
		}
		s.lmu.Unlock()
		for _, fn := range fns {
			fn(deepCopy(old), deepCopy(new))
		}
	})
}

func (s *Store[T]) deliver() {
	for {
		s.qmu.Lock()
		for len(s.queue) == 0 && !s.qclose {
			s.qcond.Wait()
		}
		if len(s.queue) == 0 {
			s.qmu.Unlock()
			return
		}
		f := s.queue[0]
		s.queue[0] = nil
		s.queue = s.queue[1:]
		s.qmu.Unlock()
		f()
	}
}

// lockFile takes the exclusive lock beside the settings file. With
// create false (for a read) it returns nil, nil when the lock file cannot
// be made because the folder is missing or not writable: the file is then
// read without the lock, and a save will fail and be reported.
func (s *Store[T]) lockFile(create bool) (*os.File, error) {
	if create {
		if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
			return nil, fmt.Errorf("settings: %w", err)
		}
	}
	f, err := os.OpenFile(s.lockPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		if !create && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS)) {
			return nil, nil
		}
		return nil, fmt.Errorf("settings: %w", err)
	}
	if err := flock.Lock(f, flock.Exclusive); err != nil {
		f.Close()
		return nil, fmt.Errorf("settings: lock %s: %w", s.lockPath, err)
	}
	return f, nil
}

func unlock(f *os.File) {
	if f != nil {
		flock.Unlock(f)
		f.Close()
	}
}

// readFile reads name; a missing file is (nil, false, nil).
func readFile(name string) ([]byte, bool, error) {
	f, err := os.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("settings: %w", err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxFileSize+1))
	if err != nil {
		return nil, false, fmt.Errorf("settings: %w", err)
	}
	return b, true, nil
}

var errTooLarge = fmt.Errorf("file is larger than %d bytes", MaxFileSize)

// parseDoc parses a settings file and migrates it to opts.Version. newer
// reports a file of a higher version.
func (s *Store[T]) parseDoc(b []byte) (doc map[string]any, newer bool, err error) {
	if len(b) > MaxFileSize {
		return nil, false, errTooLarge
	}
	doc, err = toml.Parse(b)
	if err != nil {
		return nil, false, err
	}
	if s.opts.Version <= 0 {
		return doc, false, nil
	}
	ver := 0
	if v, ok := doc[versionKey]; ok {
		n, ok := toInt(v)
		if !ok || n < 0 {
			return nil, false, fmt.Errorf("%s is not a whole number", versionKey)
		}
		ver = n
	}
	if ver > s.opts.Version {
		return doc, true, nil
	}
	for from := ver; from < s.opts.Version; from++ {
		if s.opts.Migrate != nil {
			if err := s.opts.Migrate(doc, from); err != nil {
				return nil, false, fmt.Errorf("migrating from version %d: %w", from, err)
			}
		}
	}
	if ver < s.opts.Version {
		doc[versionKey] = int64(s.opts.Version)
	}
	return doc, false, nil
}

func toInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		if int64(int(n)) == n {
			return int(n), true
		}
	}
	return 0, false
}

// apply decodes doc over a copy of v; v is unchanged on error. The
// reserved version key is left out.
func (s *Store[T]) apply(v T, doc map[string]any) (T, error) {
	if _, ok := doc[versionKey]; ok && s.opts.Version > 0 {
		doc = maps.Clone(doc)
		delete(doc, versionKey)
	}
	b, err := toml.Marshal(doc)
	if err != nil {
		return v, err
	}
	w := deepCopy(v)
	if err := toml.Unmarshal(b, &w); err != nil {
		return v, err
	}
	return w, nil
}

func toMap(v any) (map[string]any, error) {
	b, err := toml.Marshal(v)
	if err != nil {
		return nil, err
	}
	return toml.Parse(b)
}

// loadAllLocked reads every layer and makes it current. At Open a
// damaged user file is moved aside; later it is left in place and the
// current values are kept. warn holds problems the store recovered from.
func (s *Store[T]) loadAllLocked(opening bool) (warn, err error) {
	var warns []error
	base := deepCopy(s.defaults)
	for _, p := range s.system {
		b, ok, err := readFile(p)
		if err != nil {
			warns = append(warns, &CorruptError{Path: p, Err: err})
			continue
		}
		if !ok {
			continue
		}
		doc, _, err := s.parseDoc(b)
		if err == nil {
			base, err = s.apply(base, doc)
		}
		if err != nil {
			warns = append(warns, &CorruptError{Path: p, Err: err})
		}
	}
	baseMap, err := toMap(base)
	if err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}
	env, envWarns := s.readEnv(baseMap)
	warns = append(warns, envWarns...)

	lf, err := s.lockFile(false)
	if err != nil {
		return nil, err
	}
	defer unlock(lf)
	b, ok, err := readFile(s.path)
	if err != nil {
		return nil, err
	}
	user := map[string]any{}
	newer := false
	if ok {
		doc, nw, perr := s.parseDoc(b)
		if perr == nil {
			_, perr = s.apply(base, doc)
		}
		if perr != nil {
			ce := &CorruptError{Path: s.path, Err: perr}
			if !opening {
				return nil, ce
			}
			bak := s.path + ".corrupt"
			if rerr := os.Rename(s.path, bak); rerr != nil {
				return nil, fmt.Errorf("settings: %s is damaged (%v) and cannot be moved aside: %w", s.path, perr, rerr)
			}
			ce.Backup = bak
			warns = append(warns, ce)
			b, ok = nil, false
		} else {
			user, newer = doc, nw
			if nw {
				warns = append(warns, fmt.Errorf("%w: %s", ErrNewerVersion, s.path))
			}
		}
	}
	cur, err := s.build(base, user, env)
	if err != nil {
		return nil, err
	}
	s.base, s.baseMap, s.envDoc, s.newer = base, baseMap, env, newer
	s.lastData, s.haveData = b, ok
	s.setCurLocked(cur, !opening)
	return errors.Join(warns...), nil
}

// build stacks the user document and the environment over base.
func (s *Store[T]) build(base T, user, env map[string]any) (T, error) {
	v, err := s.apply(base, user)
	if err != nil {
		return v, &CorruptError{Path: s.path, Err: err}
	}
	if len(env) > 0 {
		v, err = s.apply(v, env)
		if err != nil {
			return v, &CorruptError{Path: "$" + s.opts.EnvPrefix + "_*", Err: err}
		}
	}
	return v, nil
}

// setCurLocked makes v current and, if notify is set and it differs,
// queues a notification.
func (s *Store[T]) setCurLocked(v T, notify bool) {
	nm, _ := toMap(v)
	if notify {
		om, _ := toMap(s.cur)
		if !reflect.DeepEqual(om, nm) {
			s.notifyLocked(s.cur, v)
		}
	}
	s.cur, s.last = v, nm
}

// readEnv collects the environment overrides of the scalar and array
// keys of base.
func (s *Store[T]) readEnv(base map[string]any) (map[string]any, []error) {
	if s.opts.EnvPrefix == "" {
		return nil, nil
	}
	env := map[string]any{}
	var warns []error
	var walk func(m map[string]any, path []string)
	walk = func(m map[string]any, path []string) {
		for k, v := range m {
			p := append(slices.Clone(path), k)
			if sub, ok := v.(map[string]any); ok {
				walk(sub, p)
				continue
			}
			name := envName(s.opts.EnvPrefix, p)
			raw := s.getenv(name)
			if raw == "" {
				continue
			}
			var val any = raw
			if _, isStr := v.(string); !isStr {
				doc, err := toml.Parse([]byte("v = " + raw))
				if err != nil {
					warns = append(warns, &CorruptError{Path: "$" + name, Err: err})
					continue
				}
				val = doc["v"]
			}
			// Check the value decodes on its own.
			one := map[string]any{}
			setPath(one, p, val)
			if _, err := s.apply(s.defaults, one); err != nil {
				warns = append(warns, &CorruptError{Path: "$" + name, Err: err})
				continue
			}
			setPath(env, p, val)
		}
	}
	walk(base, nil)
	return env, warns
}

func envName(prefix string, path []string) string {
	var sb strings.Builder
	sb.WriteString(prefix)
	for _, p := range path {
		sb.WriteByte('_')
		for _, r := range p {
			switch {
			case r >= 'a' && r <= 'z':
				sb.WriteRune(r - 'a' + 'A')
			case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
				sb.WriteRune(r)
			default:
				sb.WriteByte('_')
			}
		}
	}
	return sb.String()
}

// saveLocked writes the keys changed since the last load or save into
// the user's file as it is on disk now.
func (s *Store[T]) saveLocked() error {
	if s.saveT != nil {
		s.saveT.Stop()
	}
	curMap, err := toMap(s.cur)
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	var changes []change
	diff(s.last, curMap, nil, &changes)
	if len(changes) == 0 {
		return nil
	}
	if s.newer {
		return ErrNewerVersion
	}
	lf, err := s.lockFile(true)
	if err != nil {
		return err
	}
	defer unlock(lf)
	b, ok, err := readFile(s.path)
	if err != nil {
		return err
	}
	user := map[string]any{}
	outside := ok != s.haveData || !bytes.Equal(b, s.lastData)
	if ok {
		doc, newer, perr := s.parseDoc(b)
		if perr == nil && newer {
			s.newer = true
			return ErrNewerVersion
		}
		if perr == nil {
			_, perr = s.apply(s.base, doc)
		}
		if perr != nil {
			// Perhaps half-way through a hand edit: leave it, keep the
			// changes pending and try again at the next save or reload.
			return &CorruptError{Path: s.path, Err: perr}
		}
		user = doc
	}
	for _, c := range changes {
		if c.table {
			// An empty struct or map entry: the layers below may have the
			// key already, and then the file needs nothing.
			bv, _ := getPath(s.baseMap, c.path)
			if _, ok := bv.(map[string]any); !ok {
				makeTable(user, c.path)
			}
			continue
		}
		if bv, ok := getPath(s.baseMap, c.path); c.del || (ok && reflect.DeepEqual(bv, c.val)) {
			delPath(user, c.path)
		} else {
			setPath(user, c.path, c.val)
		}
	}
	if s.opts.Version > 0 {
		user[versionKey] = int64(s.opts.Version)
	}
	out, err := toml.Marshal(user)
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	if err := atomicfile.WriteFile(s.path, out, &atomicfile.Options{Perm: 0o600}); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	s.lastData, s.haveData = out, true
	if !outside {
		s.last = curMap
		return nil
	}
	// Another process changed the file: take its values for every key
	// this store did not change. The environment is not put back over the
	// keys the program just set.
	env := s.envDoc
	if len(env) > 0 {
		env = cloneDoc(env)
		for _, c := range changes {
			delPath(env, c.path)
		}
	}
	v, err := s.build(s.base, user, env)
	if err != nil {
		s.last = curMap
		return err
	}
	s.setCurLocked(v, true)
	return nil
}

// reloadOutside handles a change of the user's file seen by the watcher.
func (s *Store[T]) reloadOutside() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	lf, err := s.lockFile(false)
	if err != nil {
		s.report(err)
		return
	}
	b, ok, err := readFile(s.path)
	unlock(lf)
	if err != nil {
		s.report(err)
		return
	}
	if ok == s.haveData && bytes.Equal(b, s.lastData) {
		return // our own save, or no change
	}
	user := map[string]any{}
	newer := false
	if ok {
		doc, nw, perr := s.parseDoc(b)
		if perr == nil {
			_, perr = s.apply(s.base, doc)
		}
		if perr != nil {
			// Perhaps saved half-way through an edit: keep the
			// current values and wait for the next change.
			s.report(&CorruptError{Path: s.path, Err: perr})
			return
		}
		user, newer = doc, nw
	}
	if curMap, err := toMap(s.cur); err == nil {
		var changes []change
		diff(s.last, curMap, nil, &changes)
		if len(changes) > 0 && !newer {
			// Pending changes: saving merges them into the new file.
			s.report(s.saveLocked())
			return
		}
		if len(changes) > 0 {
			if s.saveT != nil {
				s.saveT.Stop()
			}
			s.report(fmt.Errorf("%w: %s; %d unsaved changes dropped", ErrNewerVersion, s.path, len(changes)))
		}
	}
	v, err := s.build(s.base, user, s.envDoc)
	if err != nil {
		s.report(err)
		return
	}
	s.lastData, s.haveData, s.newer = b, ok, newer
	s.setCurLocked(v, true)
}

func (s *Store[T]) startWatch() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	w, err := fswatch.New(nil)
	if err != nil {
		return fmt.Errorf("settings: watch: %w", err)
	}
	if err := w.Add(dir); err != nil {
		w.Close()
		return fmt.Errorf("settings: watch %s: %w", dir, err)
	}
	s.mu.Lock()
	s.watcher = w
	s.mu.Unlock()
	name := filepath.Base(s.path)
	go func() {
		var t *time.Timer
		for {
			select {
			case <-s.done:
				if t != nil {
					t.Stop()
				}
				return
			case e, ok := <-w.Events:
				if !ok {
					return
				}
				if filepath.Base(e.Name) != name && filepath.Base(e.From) != name {
					continue
				}
			case err, ok := <-w.Errors:
				if !ok {
					return
				}
				if !errors.Is(err, fswatch.ErrOverflow) {
					s.report(err)
					continue
				}
			}
			if t == nil {
				t = time.AfterFunc(reloadDelay, s.reloadOutside)
			} else {
				t.Reset(reloadDelay)
			}
		}
	}()
	return nil
}
