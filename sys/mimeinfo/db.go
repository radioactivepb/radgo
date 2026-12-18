package mimeinfo

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// DB is a shared-mime-info database read from a list of folders. The
// zero DB is empty: every name and content gets the fallback types. A DB
// is safe for concurrent use; it does not notice later changes to its
// files (open it again for that).
type DB struct {
	dirs []string

	exact          globSet   // all globs as written
	folded         globSet   // the case-insensitive globs in lower case
	magic          []section // highest priority first
	magicSize      int
	aliases        map[string]string
	parents        map[string][]string
	icons, generic map[string]string

	mu       sync.Mutex
	comments map[string]map[string]string // type -> lang -> text
}

// Open reads the database in dirs, each a "mime" folder as
// update-mime-database writes it, highest priority first; nil means
// SearchPath(). Missing folders and files are not errors. A file that
// cannot be read, is over a limit or is malformed is skipped (a
// malformed magic file only from the damage on), and the problems are
// returned joined in the error, wrapping ErrTooLarge, ErrFormat or the
// read error, together with a usable DB of the rest. Open keeps a copy
// of dirs to read the per-type XML files from when Comment asks.
func Open(dirs []string) (*DB, error) {
	if dirs == nil {
		dirs = SearchPath()
	}
	db := &DB{
		dirs:    slices.Clone(dirs),
		aliases: map[string]string{},
		parents: map[string][]string{},
		icons:   map[string]string{},
		generic: map[string]string{},
	}
	var errs []error
	read := func(dir, name string) []byte {
		b, err := readFile(filepath.Join(dir, name), DefaultMaxFileSize)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
		return b
	}
	noGlobs := map[string]bool{} // types whose globs higher folders replaced
	noMagic := map[string]bool{} // the same for magic
	order := 0
	for _, dir := range dirs {
		// globs2, or the older globs when a folder has no globs2.
		var gs []globEntry
		var blocked []string
		var err error
		if b := read(dir, "globs2"); b != nil {
			gs, blocked, err = parseGlobs(b, true)
		} else if b := read(dir, "globs"); b != nil {
			gs, blocked, err = parseGlobs(b, false)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("mimeinfo: %s: %w", filepath.Join(dir, "globs2"), err))
		}
		for _, g := range gs {
			if !noGlobs[g.mime] {
				g.order = order
				order++
				db.addGlob(g)
			}
		}
		for _, t := range blocked {
			noGlobs[t] = true
		}

		if b := read(dir, "magic"); b != nil {
			secs, blocked, size, err := parseMagic(b)
			if err != nil {
				errs = append(errs, fmt.Errorf("mimeinfo: %s: %w", filepath.Join(dir, "magic"), err))
			}
			for _, s := range secs {
				if !noMagic[s.mime] {
					db.magic = append(db.magic, s)
				}
			}
			db.magicSize = max(db.magicSize, size)
			for _, t := range blocked {
				noMagic[t] = true
			}
		}

		for _, f := range []struct {
			name string
			add  func(k, v string, local map[string]bool)
		}{
			{"aliases", func(k, v string, _ map[string]bool) { setOnce(db.aliases, k, v) }},
			{"subclasses", func(k, v string, local map[string]bool) {
				if _, ok := db.parents[k]; !ok || local[k] {
					local[k] = true
					if !slices.Contains(db.parents[k], v) {
						db.parents[k] = append(db.parents[k], v)
					}
				}
			}},
			{"icons", func(k, v string, _ map[string]bool) { setOnce(db.icons, k, v) }},
			{"generic-icons", func(k, v string, _ map[string]bool) { setOnce(db.generic, k, v) }},
		} {
			b := read(dir, f.name)
			if b == nil {
				continue
			}
			sep := byte(' ')
			if strings.HasSuffix(f.name, "icons") {
				sep = ':'
			}
			pairs, err := parsePairs(b, sep)
			if err != nil {
				errs = append(errs, fmt.Errorf("mimeinfo: %s: %w", filepath.Join(dir, f.name), err))
			}
			local := map[string]bool{}
			for _, p := range pairs {
				f.add(p[0], p[1], local)
			}
		}
	}
	slices.SortStableFunc(db.magic, func(a, b section) int { return b.priority - a.priority })
	db.magicSize = min(db.magicSize, DefaultMaxHeadSize)
	return db, errors.Join(errs...)
}

func setOnce(m map[string]string, k, v string) {
	if _, ok := m[k]; !ok {
		m[k] = v
	}
}

// readFile reads a whole file of at most limit bytes.
func readFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("mimeinfo: %w", err)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("mimeinfo: %s: %w", path, ErrTooLarge)
	}
	return b, nil
}

// parsePairs reads the "key<sep>value" lines of aliases, subclasses,
// icons and generic-icons. Lines that are not two valid fields are
// ignored.
func parsePairs(b []byte, sep byte) ([][2]string, error) {
	var out [][2]string
	for len(b) > 0 {
		var line []byte
		line, b, _ = bytes.Cut(b, []byte{'\n'})
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		k, v, ok := bytes.Cut(line, []byte{sep})
		if !ok {
			continue
		}
		key := clean(string(k))
		val := strings.TrimSpace(string(v))
		if sep == ' ' {
			val = clean(val)
		} else if !validIconName(val) {
			val = ""
		}
		if key == "" || val == "" {
			continue
		}
		if len(out) == maxPairs {
			return nil, ErrTooLarge
		}
		out = append(out, [2]string{key, val})
	}
	return out, nil
}

func validIconName(s string) bool {
	if s == "" || len(s) > 255 || s == "." || s == ".." {
		return false
	}
	return !strings.ContainsAny(s, "/\\\x00")
}

// canonical returns the type cleaned and with its alias resolved.
func (db *DB) canonical(mime string) string {
	m := clean(mime)
	if a, ok := db.aliases[m]; ok {
		return a
	}
	return m
}

// TypeOf returns the type of a file called name whose first bytes are
// head, as the package-level TypeOf does, from this database.
func (db *DB) TypeOf(name string, head []byte) string {
	var globs []string
	if name != "" {
		globs = db.matchGlobs(baseName(name))
	}
	if len(globs) == 1 {
		return globs[0]
	}
	if m, ok := db.matchMagic(head, globs); ok {
		for _, g := range globs {
			if db.IsA(g, m) {
				return g
			}
		}
		return m
	}
	if len(globs) > 0 {
		return globs[0]
	}
	return fallback(head)
}

// TypeOfFile returns the type of the file at path, as the package-level
// TypeOfFile does, from this database.
func (db *DB) TypeOfFile(path string) (string, error) { return typeOfFile(db, path) }

// MagicSize returns how many bytes of a file the content rules look at,
// at most DefaultMaxHeadSize.
func (db *DB) MagicSize() int { return db.magicSize }

// IconNames returns icon names for the type, best first, as the
// package-level IconNames does, from this database.
func (db *DB) IconNames(mime string) []string {
	m := db.canonical(mime)
	if m == "" || strings.HasSuffix(m, "/*") {
		return nil
	}
	d := derivedIcons(m)
	var out []string
	if ic := db.icons[m]; ic != "" {
		out = append(out, ic)
	}
	out = append(out, d[0])
	if g := db.generic[m]; g != "" {
		out = append(out, g)
	} else {
		out = append(out, d[1])
	}
	return slices.Compact(out)
}

// IsA reports whether the type is parent or a kind of it, as the
// package-level IsA does, from this database.
func (db *DB) IsA(mime, parent string) bool {
	m, p := db.canonical(mime), db.canonical(parent)
	if m == "" || p == "" {
		return false
	}
	budget := 1024
	return db.isA(m, p, 0, &budget)
}

func (db *DB) isA(m, p string, depth int, budget *int) bool {
	if genericIsA(m, p) {
		return true
	}
	if depth >= maxDepth || *budget <= 0 {
		return false
	}
	for _, q := range db.parents[m] {
		*budget--
		if a, ok := db.aliases[q]; ok {
			q = a
		}
		if db.isA(q, p, depth+1, budget) {
			return true
		}
	}
	return false
}
