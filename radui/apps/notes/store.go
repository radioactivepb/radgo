package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Store is a folder of Markdown notes: every .md file under Root is a
// note, and subfolders group them. Paths in the API are relative to
// Root, with forward slashes. Deleted notes go to .trash so they can be
// restored.
type Store struct {
	Root string
}

// trashDir holds deleted notes, inside Root but hidden from the tree.
const trashDir = ".trash"

// Tree is the notes folder's structure: folder paths map to their
// children (folders first, then notes, each sorted by name), with ""
// as the top.
type Tree struct {
	Children map[string][]string
	Dirs     map[string]bool
	Notes    []string // every note, sorted
}

// IsNote reports whether a file name is a note.
func IsNote(name string) bool {
	return strings.EqualFold(path.Ext(name), ".md") && !strings.HasPrefix(name, ".")
}

// Title is the name a note shows: its file name without .md.
func Title(rel string) string {
	b := path.Base(rel)
	return strings.TrimSuffix(b, path.Ext(b))
}

// abs returns the file of rel, a clean path under Root with forward
// slashes ("" is Root itself). It refuses every path that could name a
// file outside Root on any system: a backslash is a separator on
// Windows, so it is not allowed anywhere (a notes folder is often
// shared between systems), and the path must also be local by the
// rules of the system it runs on (on Windows that rules out drive
// letters, colons and device names such as NUL). A note's image source
// comes here unchecked (#260).
func (s *Store) abs(rel string) (string, error) {
	clean := path.Clean("/" + rel)[1:]
	if clean != rel || strings.HasPrefix(rel, "../") || strings.ContainsRune(rel, '\\') ||
		rel != "" && !localName(filepath.FromSlash(rel)) {
		return "", fmt.Errorf("notes: bad path %q", rel)
	}
	return filepath.Join(s.Root, filepath.FromSlash(rel)), nil
}

// Scan reads the folder structure.
func (s *Store) Scan() (*Tree, error) {
	t := &Tree{Children: map[string][]string{}, Dirs: map[string]bool{"": true}}
	err := filepath.WalkDir(s.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == s.Root {
				return err
			}
			return nil // skip unreadable entries
		}
		if p == s.Root {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(s.Root, p)
		rel = filepath.ToSlash(rel)
		parent := path.Dir(rel)
		if parent == "." {
			parent = ""
		}
		switch {
		case d.IsDir():
			t.Dirs[rel] = true
			t.Children[parent] = append(t.Children[parent], rel)
		case IsNote(name):
			t.Children[parent] = append(t.Children[parent], rel)
			t.Notes = append(t.Notes, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for k, kids := range t.Children {
		sort.Slice(kids, func(i, j int) bool {
			a, b := kids[i], kids[j]
			if t.Dirs[a] != t.Dirs[b] {
				return t.Dirs[a]
			}
			return lessName(path.Base(a), path.Base(b))
		})
		t.Children[k] = kids
	}
	sort.Strings(t.Notes)
	return t, nil
}

// lessName orders names case-insensitively, with numbers by value
// ("Note 2" before "Note 10").
func lessName(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for a != "" && b != "" {
		da, db := digits(a), digits(b)
		if da > 0 && db > 0 {
			na, nb := strings.TrimLeft(a[:da], "0"), strings.TrimLeft(b[:db], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			a, b = a[da:], b[db:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func digits(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}

// Read returns a note's text.
func (s *Store) Read(rel string) (string, error) {
	p, err := s.abs(rel)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(p)
	return string(b), err
}

// Write saves a note's text atomically: a temporary file in the same
// folder, synced, then renamed over the note. A symlinked note is
// written through to its target; the link stays.
func (s *Store) Write(rel, text string) error {
	p, err := s.abs(rel)
	if err != nil {
		return err
	}
	// Save through a symlinked note to its target, not over the link.
	if li, err := os.Lstat(p); err == nil && li.Mode()&os.ModeSymlink != 0 {
		if t, err := filepath.EvalSymlinks(p); err == nil {
			p = t
		}
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p), ".save-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // after a successful rename this fails harmlessly
	if _, err := f.WriteString(text); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if fi, err := os.Stat(p); err == nil {
		os.Chmod(tmp, fi.Mode().Perm())
	}
	return os.Rename(tmp, p)
}

// unique returns dir/base+ext, or with " 2", " 3"... added until no
// such file exists and the name may be used (CON on Windows may not, so
// a note titled CON is "CON 2.md" there).
func (s *Store) unique(dir, base, ext string) (string, error) {
	return s.free(dir, base, ext, "")
}

// free is unique for an item that is already there as self ("" for a
// new one): self's own name is free for it, also one that differs from
// it only in case where the file system takes both for the same file.
func (s *Store) free(dir, base, ext, self string) (string, error) {
	for i := 1; i < 10000; i++ {
		name := base + ext
		if i > 1 {
			name = fmt.Sprintf("%s %d%s", base, i, ext)
		}
		if !localName(name) {
			continue // a device name on Windows, such as CON or NUL
		}
		rel := path.Join(dir, name)
		p, err := s.abs(rel)
		if err != nil {
			return "", err
		}
		if rel == self {
			return rel, nil
		}
		di, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return rel, nil
		}
		if err == nil && self != "" && strings.EqualFold(rel, self) {
			if src, err := s.abs(self); err == nil {
				if si, err := os.Lstat(src); err == nil && os.SameFile(si, di) {
					return rel, nil
				}
			}
		}
	}
	return "", errors.New("notes: no free name")
}

// localName tells whether name, a relative path, may name a file under
// the notes folder (filepath.IsLocal): on Windows device names such as
// CON, NUL or COM1 may not. It is a variable so tests on every system
// can stand in for Windows.
var localName = func(name string) bool { return filepath.IsLocal(name) }

// Create makes a new note in folder dir, named after title (made
// unique), holding text, and returns its path.
func (s *Store) Create(dir, title, text string) (string, error) {
	rel, err := s.unique(dir, safeName(title, "Untitled"), ".md")
	if err != nil {
		return "", err
	}
	return rel, s.Write(rel, text)
}

// CreateFolder makes a new folder in dir and returns its path.
func (s *Store) CreateFolder(dir, name string) (string, error) {
	rel, err := s.unique(dir, safeName(name, "New folder"), "")
	if err != nil {
		return "", err
	}
	p, _ := s.abs(rel)
	return rel, os.Mkdir(p, 0o755)
}

// Retitle renames the note rel after title, in its folder, and returns
// its new path. Unlike Rename it does not fail over a taken name: it
// adds " 2", " 3"... as Create does, and never writes over another
// file. A title that holds nothing for a name leaves the note as it is.
func (s *Store) Retitle(rel, title string) (string, error) {
	base := safeName(title, "")
	if base == "" {
		return rel, nil
	}
	src, err := s.abs(rel)
	if err != nil {
		return "", err
	}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	to, err := s.free(dir, base, ".md", rel)
	if err != nil || to == rel {
		return rel, err
	}
	dst, err := s.abs(to)
	if err != nil {
		return "", err
	}
	return to, os.Rename(src, dst)
}

// windowsNames tells whether file names follow Windows's rules. It is a
// variable so tests on every system can stand in for Windows.
var windowsNames = os.PathSeparator == '\\'

// safeName turns a title into a file name: no slashes or control
// characters (on Windows, none of the characters it refuses in a name),
// no leading dots, not empty.
func safeName(s, fallback string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '/' || r == '\\' || r < 0x20 || r == 0x7f:
			return ' '
		case windowsNames && strings.ContainsRune(`<>:"|?*`, r):
			return ' '
		}
		return r
	}, s)
	s = strings.TrimLeft(strings.TrimSpace(s), ".")
	s = strings.TrimSpace(s)
	if len(s) > 120 {
		// Cut on a character boundary: half a character makes a name
		// that is not valid UTF-8, which macOS refuses.
		n := 120
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = strings.TrimSpace(s[:n])
	}
	if s == "" {
		return fallback
	}
	return s
}

// Rename gives a note or folder a new name in the same folder and
// returns its new path. Notes keep their .md extension: a trailing .md
// in name is not doubled, any other dot is part of the name. It fails if
// another file has the name, also one that differs only in case.
func (s *Store) Rename(rel, name string) (string, error) {
	src, err := s.abs(rel)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(src)
	if err != nil {
		return "", err
	}
	name = safeName(name, "")
	if name == "" {
		return "", errors.New("notes: empty name")
	}
	if !fi.IsDir() {
		if strings.EqualFold(path.Ext(name), ".md") {
			name = strings.TrimSuffix(name, path.Ext(name))
		}
		name += ".md"
		if strings.EqualFold(path.Ext(name), ".md") && Title(name) == "" {
			return "", errors.New("notes: empty name")
		}
	}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	to := path.Join(dir, name)
	if to == rel {
		return rel, nil
	}
	dst, err := s.abs(to)
	if err != nil {
		return "", fmt.Errorf("notes: %q cannot be a file name here", name)
	}
	if di, err := os.Lstat(dst); err == nil {
		// A change of case only is allowed when dst is the note itself
		// (case-insensitive file system); elsewhere it is another file.
		if si, err := os.Lstat(src); !strings.EqualFold(to, rel) || err != nil || !os.SameFile(si, di) {
			return "", fmt.Errorf("notes: %s already exists", name)
		}
	}
	return to, os.Rename(src, dst)
}

// Move puts a note or folder into folder dir and returns its new path.
// Moving into the folder it is already in changes nothing.
func (s *Store) Move(rel, dir string) (string, error) {
	src, err := s.abs(rel)
	if err != nil {
		return "", err
	}
	if dir == rel || strings.HasPrefix(dir+"/", rel+"/") {
		return "", errors.New("notes: cannot move a folder into itself")
	}
	if path.Clean("/"+path.Dir(rel)) == path.Clean("/"+dir) {
		return rel, nil // already there
	}
	base := path.Base(rel)
	ext := path.Ext(base)
	if fi, err := os.Stat(src); err == nil && fi.IsDir() {
		ext = ""
	}
	to, err := s.unique(dir, strings.TrimSuffix(base, ext), ext)
	if err != nil {
		return "", err
	}
	dst, _ := s.abs(to)
	return to, os.Rename(src, dst)
}

// Trash moves a note or folder into .trash and returns where it went,
// for Restore.
func (s *Store) Trash(rel string) (string, error) {
	src, err := s.abs(rel)
	if err != nil {
		return "", err
	}
	tdir := filepath.Join(s.Root, trashDir)
	if err := os.MkdirAll(tdir, 0o755); err != nil {
		return "", err
	}
	stamp := time.Now().Format("20060102-150405")
	base := path.Base(rel)
	ext := path.Ext(base)
	to, err := s.unique(trashDir, strings.TrimSuffix(base, ext)+" "+stamp, ext)
	if err != nil {
		return "", err
	}
	dst, _ := s.abs(to)
	return to, os.Rename(src, dst)
}

// Restore puts a trashed item back at rel (or a free name beside it).
func (s *Store) Restore(trashed, rel string) (string, error) {
	src, err := s.abs(trashed)
	if err != nil {
		return "", err
	}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	if p, _ := s.abs(dir); p != "" {
		os.MkdirAll(p, 0o755)
	}
	base := path.Base(rel)
	ext := path.Ext(base)
	to, err := s.unique(dir, strings.TrimSuffix(base, ext), ext)
	if err != nil {
		return "", err
	}
	dst, _ := s.abs(to)
	return to, os.Rename(src, dst)
}
