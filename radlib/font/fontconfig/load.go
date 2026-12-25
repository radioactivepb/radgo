package fontconfig

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Load reads the configuration named by opt (nil for defaults), following
// <include> elements, including directories (conf.d: the files whose
// names start with an ASCII digit and end in ".conf", in byte order) and
// ignore_missing, as fontconfig does. A relative include is looked up in
// the $FONTCONFIG_PATH directories, then in the system's configuration
// directory (such as /etc/fonts), and last in the top-level file's
// directory, where fontconfig does not look; prefix="xdg" means $XDG_CONFIG_HOME (default ~/.config), so
// the user's ~/.config/fontconfig/fonts.conf is read where the system
// configuration includes it. A file already read is not read again.
//
// A missing included file is listed in Skipped (and is not an error); so
// is a malformed included file, which contributes nothing. A malformed
// top-level file is an error wrapping ErrSyntax. A missing default
// top-level file gives an empty Config and no error; a missing
// Options.File is an error wrapping fs.ErrNotExist. Files that are not
// regular files (FIFOs, devices) are skipped without being opened for
// blocking reads. Past a limit Load returns the Config read so far with
// an error wrapping ErrTooLarge. The returned Config is never nil.
func Load(opt *Options) (*Config, error) {
	l := newLoader(opt)
	top, explicit := l.topFile(opt)
	if top == "" {
		return l.cfg, nil
	}
	// The order of relative includes: $FONTCONFIG_PATH (already there)
	// and the built-in directory, as fontconfig has them, then the
	// top-level file's directory for what neither has.
	l.configDirs = append(l.configDirs, systemConfigDirs(runtime.GOOS)...)
	l.configDirs = append(l.configDirs, filepath.Dir(top))
	err := l.loadFile(top, 0, true)
	if errors.Is(err, fs.ErrNotExist) && !explicit {
		return &Config{}, nil
	}
	if err != nil && !errors.Is(err, ErrTooLarge) {
		return &Config{}, err
	}
	return l.cfg, err
}

type loader struct {
	fsys       fs.FS
	getenv     func(string) string
	maxFiles   int
	maxBytes   int64
	maxDepth   int
	follow     bool // follow includes (Load) or list them (Parse)
	nfiles     int
	nbytes     int64
	nelems     int // XML elements read, all files
	nentries   int // directory entries read, plus one per directory
	globBytes  int
	seen       map[string]bool // cleaned paths of files and directories read
	seenID     map[fileID]bool // the same, by file identity where known
	configDirs []string        // for relative includes
	cfg        *Config
}

func newLoader(opt *Options) *loader {
	l := &loader{follow: true, seen: map[string]bool{}, seenID: map[fileID]bool{}, cfg: &Config{},
		maxFiles: DefaultMaxFiles, maxBytes: DefaultMaxBytes, maxDepth: DefaultMaxDepth}
	if opt == nil {
		opt = &Options{}
	}
	l.fsys = opt.FS
	l.getenv = getenvOr(opt.Getenv)
	if opt.MaxFiles > 0 {
		l.maxFiles = opt.MaxFiles
	}
	if opt.MaxBytes > 0 {
		l.maxBytes = opt.MaxBytes
	}
	if opt.MaxDepth > 0 {
		l.maxDepth = opt.MaxDepth
	}
	for _, d := range filepath.SplitList(l.getenv("FONTCONFIG_PATH")) {
		if filepath.IsAbs(d) {
			l.configDirs = append(l.configDirs, d)
		}
	}
	return l
}

// systemConfigDirs are where the platform's fontconfig keeps fonts.conf.
func systemConfigDirs(goos string) []string {
	switch goos {
	case "linux", "android", "illumos", "solaris", "aix", "hurd":
		return []string{"/etc/fonts"}
	case "freebsd", "openbsd", "dragonfly":
		return []string{"/usr/local/etc/fonts", "/etc/fonts"}
	case "netbsd":
		return []string{"/usr/pkg/etc/fonts", "/etc/fonts"}
	}
	return nil // darwin, ios, windows, plan9, js, wasip1
}

// topFile picks the top-level file; explicit is true when the caller or
// the environment named it.
func (l *loader) topFile(opt *Options) (string, bool) {
	if opt != nil && opt.File != "" {
		return opt.File, true
	}
	if f := l.getenv("FONTCONFIG_FILE"); f != "" {
		if !filepath.IsAbs(f) {
			if dirs := l.configDirs; len(dirs) > 0 {
				f = filepath.Join(dirs[0], f)
			} else if sys := systemConfigDirs(runtime.GOOS); len(sys) > 0 {
				f = filepath.Join(sys[0], f)
			} else {
				return "", false
			}
		}
		return f, true
	}
	for _, d := range l.configDirs {
		if f := filepath.Join(d, "fonts.conf"); l.exists(f) {
			return f, false
		}
	}
	sys := systemConfigDirs(runtime.GOOS)
	for _, d := range sys {
		if f := filepath.Join(d, "fonts.conf"); l.exists(f) {
			return f, false
		}
	}
	if len(sys) > 0 {
		return filepath.Join(sys[0], "fonts.conf"), false
	}
	return "", false
}

// fsPath turns an absolute path into a name in l.fsys.
func fsPath(p string) string {
	p = filepath.ToSlash(filepath.Clean(p))
	if v := filepath.VolumeName(p); v != "" {
		p = p[len(v):]
	}
	p = strings.TrimLeft(p, "/")
	if p == "" {
		return "."
	}
	return p
}

func (l *loader) stat(p string) (fs.FileInfo, error) {
	if l.fsys != nil {
		return fs.Stat(l.fsys, fsPath(p))
	}
	return os.Stat(p)
}

func (l *loader) exists(p string) bool {
	_, err := l.stat(p)
	return err == nil
}

// readFile reads a regular file, which stat returned fi for, within the
// byte budget.
func (l *loader) readFile(p string, fi fs.FileInfo) ([]byte, error) {
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", p)
	}
	left := l.maxBytes - l.nbytes
	if fi.Size() > left {
		return nil, fmt.Errorf("%w: %s would pass %d bytes in all", ErrTooLarge, p, l.maxBytes)
	}
	var f fs.File
	var err error
	if l.fsys != nil {
		f, err = l.fsys.Open(fsPath(p))
	} else {
		f, err = openFile(p)
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", p)
	}
	data, err := io.ReadAll(io.LimitReader(f, left+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > left {
		return nil, fmt.Errorf("%w: %s would pass %d bytes in all", ErrTooLarge, p, l.maxBytes)
	}
	l.nbytes += int64(len(data))
	return data, nil
}

// readDir lists a conf.d directory: names starting with a digit and
// ending in ".conf", in byte order.
func (l *loader) readDir(p string) ([]string, error) {
	var f fs.File
	var err error
	if l.fsys != nil {
		f, err = l.fsys.Open(fsPath(p))
	} else {
		f, err = openFile(p)
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d, ok := f.(fs.ReadDirFile)
	if !ok {
		return nil, fmt.Errorf("%s: not a directory", p)
	}
	var names []string
	read := 0
	for {
		batch, err := d.ReadDir(256)
		read += len(batch)
		l.nentries += len(batch)
		if l.nentries > maxDirEntriesTotal {
			return nil, fmt.Errorf("%w: over %d directory entries in all", ErrTooLarge, maxDirEntriesTotal)
		}
		for _, e := range batch {
			n := e.Name()
			if n != "" && n[0] >= '0' && n[0] <= '9' && strings.HasSuffix(n, ".conf") && len(n) > len(".conf") {
				names = append(names, n)
			}
		}
		if read > maxDirEntries {
			return nil, fmt.Errorf("%w: %s has over %d entries", ErrTooLarge, p, maxDirEntries)
		}
		if err == io.EOF || len(batch) == 0 {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(names)
	return names, nil
}

// loadFile reads and interprets one file. top marks the top-level file,
// whose errors are returned rather than listed in Skipped.
func (l *loader) loadFile(p string, depth int, top bool) error {
	p = filepath.Clean(p)
	if l.seen[p] {
		return nil
	}
	if l.nfiles >= l.maxFiles {
		return fmt.Errorf("%w: more than %d files", ErrTooLarge, l.maxFiles)
	}
	fi, err := l.stat(p)
	if err == nil && l.seenFile(p, fi) {
		return nil
	}
	var data []byte
	if err == nil {
		data, err = l.readFile(p, fi)
	}
	if err != nil {
		if top || errors.Is(err, ErrTooLarge) {
			return err
		}
		l.skip(p, 0, "not read: "+err.Error())
		return nil
	}
	l.nfiles++
	l.cfg.files = append(l.cfg.files, p)
	err = l.parseFile(p, data, depth)
	if err != nil && !top && !errors.Is(err, ErrTooLarge) {
		l.skip(p, 0, err.Error())
		return nil
	}
	return err
}

// seenFile reports whether the file or directory p, with info fi, was
// read already, under this or another name (a symbolic link, "..", a
// second $FONTCONFIG_PATH directory), and marks it read.
func (l *loader) seenFile(p string, fi fs.FileInfo) bool {
	id, ok := idOf(fi)
	if l.seen[p] || ok && l.seenID[id] {
		return true
	}
	l.seen[p] = true
	if ok {
		l.seenID[id] = true
	}
	return false
}

func (l *loader) skip(file string, line int, why string) {
	if len(l.cfg.skipped) >= maxSkipped {
		l.cfg.more++
		return
	}
	if line > 0 {
		l.cfg.skipped = append(l.cfg.skipped, fmt.Sprintf("%s:%d: %s", file, line, why))
	} else {
		l.cfg.skipped = append(l.cfg.skipped, file+": "+why)
	}
}

// parseFile interprets one file's elements in document order, following
// includes where they stand.
func (l *loader) parseFile(name string, data []byte, depth int) error {
	root, err := parseXML(data, &l.nelems)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	for _, n := range root.kids {
		switch n.name {
		case "dir":
			if d, ok := l.resolveDir(name, n); ok {
				if !slices.Contains(l.cfg.dirs, d) {
					l.cfg.dirs = append(l.cfg.dirs, d)
				}
			} else {
				l.skip(name, n.line, "<dir>"+n.value()+"</dir>: not resolved")
			}
		case "reset-dirs":
			l.cfg.dirs = nil
		case "include":
			if err := l.include(name, n, depth); err != nil {
				return err
			}
		case "alias":
			rules, why := parseAlias(n)
			l.cfg.rules = append(l.cfg.rules, rules...)
			if why != "" {
				l.skip(name, n.line, "<alias>: "+why)
			}
		case "match":
			r, ok, why := parseMatch(n)
			if ok {
				l.cfg.rules = append(l.cfg.rules, r)
			}
			if why != "" {
				l.skip(name, n.line, "<match>: "+why)
			}
		case "selectfont":
			l.selectfont(name, n)
		case "description", "cachedir", "config", "rules", "remap-dir":
			// Not about which fonts or settings are chosen.
		default:
			l.skip(name, n.line, "<"+n.name+">")
		}
	}
	return nil
}

func (l *loader) selectfont(file string, n *node) {
	for _, k := range n.kids {
		var list *[]glob
		switch k.name {
		case "rejectfont":
			list = &l.cfg.rejects
		case "acceptfont":
			list = &l.cfg.accepts
		default:
			continue
		}
		for _, g := range k.kids {
			switch g.name {
			case "glob":
				v := l.expandHome(g.value())
				if v == "" {
					continue
				}
				c, ok := compileGlob(v)
				switch {
				case len(l.cfg.accepts)+len(l.cfg.rejects) >= maxGlobs || l.globBytes+len(v) > maxGlobBytes:
					l.skip(file, g.line, "<glob>: over the limit of globs")
				case len(v) > maxString || !ok:
					l.skip(file, g.line, "<glob>: not supported")
				default:
					l.globBytes += len(v)
					*list = append(*list, c)
				}
			default:
				l.skip(file, g.line, "<"+k.name+"><"+g.name+">")
			}
		}
	}
}

// expandHome replaces a leading "~" with $HOME; "" when HOME is unset.
func (l *loader) expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home := l.getenv("HOME")
		if home == "" {
			return ""
		}
		return filepath.Join(home, p[1:])
	}
	return p
}

// xdgHome returns $env or $HOME/fallback.
func (l *loader) xdgHome(env, fallback string) string {
	if d := l.getenv(env); d != "" && filepath.IsAbs(d) {
		return d
	}
	if home := l.getenv("HOME"); home != "" {
		return filepath.Join(home, fallback)
	}
	return ""
}

func (l *loader) resolveDir(file string, n *node) (string, bool) {
	p := n.value()
	if p == "" {
		return "", false
	}
	switch n.get("prefix") {
	case "xdg":
		base := l.xdgHome("XDG_DATA_HOME", ".local/share")
		if base == "" {
			return "", false
		}
		p = filepath.Join(base, p)
	case "relative":
		if !filepath.IsAbs(p) {
			p = filepath.Join(filepath.Dir(file), p)
		}
	default:
		p = l.expandHome(p)
	}
	if !filepath.IsAbs(p) {
		return "", false
	}
	return filepath.Clean(p), true
}

func (l *loader) include(file string, n *node, depth int) error {
	p := n.value()
	missingOK := n.get("ignore_missing") == "yes"
	if !l.follow {
		l.skip(file, n.line, "<include>"+p+"</include> not followed")
		return nil
	}
	if depth+1 > l.maxDepth {
		return fmt.Errorf("%w: includes nested over %d deep at %s", ErrTooLarge, l.maxDepth, file)
	}
	var cands []string
	switch {
	case p == "":
		return nil
	case n.get("prefix") == "xdg":
		base := l.xdgHome("XDG_CONFIG_HOME", ".config")
		if base == "" {
			return nil
		}
		cands = []string{filepath.Join(base, p)}
	case n.get("prefix") == "relative" && !filepath.IsAbs(p):
		cands = []string{filepath.Join(filepath.Dir(file), p)}
	case p[0] == '~':
		if p = l.expandHome(p); p == "" {
			return nil
		}
		cands = []string{p}
	case filepath.IsAbs(p):
		cands = []string{p}
	default:
		for _, d := range l.configDirs {
			cands = append(cands, filepath.Join(d, p))
		}
	}
	target := ""
	var fi fs.FileInfo
	for _, c := range cands {
		var err error
		if fi, err = l.stat(c); err == nil {
			target = c
			break
		}
	}
	if target == "" {
		if !missingOK && len(cands) > 0 {
			l.skip(file, n.line, "include "+cands[len(cands)-1]+" is missing")
		}
		return nil
	}
	if !fi.IsDir() {
		return l.loadFile(target, depth+1, false)
	}
	// A directory already read adds nothing (its files were seen), and
	// listing it again for every <include> of it is what an attacker
	// would repeat.
	target = filepath.Clean(target)
	if l.seenFile(target, fi) {
		return nil
	}
	l.nentries++ // opening a directory costs, even an empty one
	names, err := l.readDir(target)
	if err != nil {
		if errors.Is(err, ErrTooLarge) {
			return err
		}
		l.skip(target, 0, "not read: "+err.Error())
		return nil
	}
	for _, name := range names {
		if err := l.loadFile(filepath.Join(target, name), depth+1, false); err != nil {
			return err
		}
	}
	return nil
}
