package glob

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"sync"
)

// irule is a parsed ignore rule.
type irule struct {
	Rule
	never bool   // malformed: matches nothing
	text  string // the pattern to match: no '!', trailing '/' or leading '/'
	fast  int    // fastNone, fastLiteral, fastSuffix ("*lit"), fastPrefix ("lit*")
	lit   string
	prog  *prog
	pool  sync.Pool // *machine
}

const (
	fastNone = iota
	fastLiteral
	fastSuffix
	fastPrefix
)

// ignoreLimits are the resolved IgnoreOptions limits.
type ignoreLimits struct {
	maxFileSize                                      int64
	maxRules, maxTotalBytes, maxFiles, maxPatternLen int
}

func (ig *Ignore) limit() ignoreLimits {
	o := &ig.opt
	l := ignoreLimits{o.MaxFileSize, o.MaxRules, o.MaxTotalRuleBytes, o.MaxFiles, o.MaxPatternLength}
	l.maxFileSize = limit(l.maxFileSize, DefaultMaxIgnoreFileSize, math.MaxInt64)
	l.maxRules = limit(l.maxRules, DefaultMaxRules, math.MaxInt)
	l.maxTotalBytes = limit(l.maxTotalBytes, DefaultMaxTotalRuleBytes, math.MaxInt)
	l.maxFiles = limit(l.maxFiles, DefaultMaxIgnoreFiles, math.MaxInt)
	l.maxPatternLen = limit(l.maxPatternLen, DefaultMaxPatternLength, math.MaxInt)
	return l
}

func (ig *Ignore) fileName() string {
	if ig.opt.FileName != "" {
		return ig.opt.FileName
	}
	return ".gitignore"
}

// clone returns a copy of ig that can take more rules without changing
// ig. Rules themselves are immutable and shared.
func (ig *Ignore) clone() *Ignore {
	c := &Ignore{}
	if ig == nil {
		return c
	}
	c.opt = ig.opt
	c.nrules, c.totalBytes = ig.nrules, ig.totalBytes
	c.dirs = append([]string(nil), ig.dirs...)
	if ig.byDir != nil {
		c.byDir = make(map[string][]*irule, len(ig.byDir))
		for d, rs := range ig.byDir {
			c.byDir[d] = rs[:len(rs):len(rs)] // appends copy
		}
	}
	return c
}

// trimTrailingSpaces removes unescaped trailing spaces, as git's
// trim_trailing_spaces does: a backslash escapes the next byte, and a
// backslash at the very end stops the trimming.
func trimTrailingSpaces(s string) string {
	lastSpace := -1
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ':
			if lastSpace < 0 {
				lastSpace = i
			}
		case '\\':
			i++
			if i == len(s) {
				return s
			}
			lastSpace = -1
		default:
			lastSpace = -1
		}
	}
	if lastSpace >= 0 {
		return s[:lastSpace]
	}
	return s
}

// parseRules parses an ignore file's data into rules for dir, checking
// the rule limits against what ig already holds. It returns the rules and
// their total length.
func (ig *Ignore) parseRules(dir, source string, data []byte) ([]*irule, int, error) {
	lim := ig.limit()
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var rules []*irule
	total := 0
	for k, raw := range strings.Split(string(data), "\n") {
		line := k + 1
		if raw == "" || raw[0] == '#' {
			continue
		}
		text := trimTrailingSpaces(strings.TrimSuffix(raw, "\r"))
		if text == "" {
			continue
		}
		if len(text) > lim.maxPatternLen {
			return nil, 0, &limitError{msg: fmt.Sprintf("%s:%d: rule longer than %d bytes", source, line, lim.maxPatternLen)}
		}
		total += len(text)
		if ig.nrules+len(rules)+1 > lim.maxRules {
			return nil, 0, &limitError{msg: "more than " + strconv.Itoa(lim.maxRules) + " ignore rules"}
		}
		if ig.totalBytes+total > lim.maxTotalBytes {
			return nil, 0, &limitError{msg: "ignore rules longer than " + strconv.Itoa(lim.maxTotalBytes) + " bytes in total"}
		}
		rules = append(rules, ig.newRule(dir, source, line, text))
	}
	return rules, total, nil
}

// newRule parses one rule line.
func (ig *Ignore) newRule(dir, source string, line int, text string) *irule {
	r := &irule{Rule: Rule{Pattern: text, Source: source, Line: line, Dir: dir}}
	p := text
	if strings.HasPrefix(p, "!") {
		r.Negate = true
		p = p[1:]
	}
	if strings.HasSuffix(p, "/") {
		r.DirOnly = true
		p = p[:len(p)-1]
	}
	r.Anchored = strings.Contains(p, "/")
	p = strings.TrimPrefix(p, "/")
	r.text = p
	ps := &parser{src: p, bytes: true, maxDepth: 1}
	nodes, err := ps.parse()
	if err != nil || p == "" {
		r.never = true
		return r
	}
	r.prog = compile(nodes, true, ig.opt.IgnoreCase, false)
	r.fast, r.lit = fastPath(nodes)
	return r
}

// fastPath recognizes a literal, "*literal" and "literal*" without '/'.
func fastPath(nodes []node) (int, string) {
	lit := func(ns []node) (string, bool) {
		var b strings.Builder
		for _, nd := range ns {
			if nd.alt || nd.it.kind != itemChar {
				return "", false
			}
			b.WriteString(nd.it.lit)
		}
		return b.String(), true
	}
	if s, ok := lit(nodes); ok {
		return fastLiteral, s
	}
	n := len(nodes)
	if n >= 2 && !nodes[0].alt && nodes[0].it.kind == itemStar {
		if s, ok := lit(nodes[1:]); ok {
			return fastSuffix, s
		}
	}
	if n >= 2 && !nodes[n-1].alt && nodes[n-1].it.kind == itemStar {
		if s, ok := lit(nodes[:n-1]); ok {
			return fastPrefix, s
		}
	}
	return fastNone, ""
}

// match reports whether name (a base name or a path below the rule's
// directory) matches the rule's pattern.
func (r *irule) match(name string, fold bool) bool {
	eq := func(a, b string) bool {
		if fold {
			return asciiEqualFold(a, b)
		}
		return a == b
	}
	switch r.fast {
	case fastLiteral:
		return eq(r.lit, name)
	case fastSuffix:
		return len(name) >= len(r.lit) && eq(name[len(name)-len(r.lit):], r.lit) && !strings.Contains(name[:len(name)-len(r.lit)], "/")
	case fastPrefix:
		return len(name) >= len(r.lit) && eq(name[:len(r.lit)], r.lit) && !strings.Contains(name[len(r.lit):], "/")
	}
	m, ok := r.pool.Get().(*machine)
	if !ok {
		m = newMachine(r.prog)
	}
	ok = m.match(name)
	r.pool.Put(m)
	return ok
}

func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if asciiLower(rune(a[i])) != asciiLower(rune(b[i])) {
			return false
		}
	}
	return true
}

// matches reports whether the rule applies to path.
func (r *irule) matches(path string, isDir, fold bool) bool {
	if r.never || r.DirOnly && !isDir {
		return false
	}
	rel := path
	if r.Dir != "" {
		if len(path) <= len(r.Dir) || path[len(r.Dir)] != '/' || path[:len(r.Dir)] != r.Dir {
			return false
		}
		rel = path[len(r.Dir)+1:]
	}
	if !r.Anchored {
		rel = rel[strings.LastIndexByte(rel, '/')+1:]
	}
	return r.match(rel, fold)
}

// decide returns the highest-precedence rule matching path itself, not
// looking at its parent directories, or nil.
func (ig *Ignore) decide(path string, isDir bool) *irule {
	fold := ig.opt.IgnoreCase
	try := func(dir string) *irule {
		rs := ig.byDir[dir]
		for i := len(rs) - 1; i >= 0; i-- {
			if rs[i].matches(path, isDir, fold) {
				return rs[i]
			}
		}
		return nil
	}
	// Deeper directories first; a directory's own rules do not apply
	// to it.
	for i := len(path) - 1; i > 0; i-- {
		if path[i] == '/' {
			if r := try(path[:i]); r != nil {
				return r
			}
		}
	}
	return try("")
}

func depth(dir string) int {
	if dir == "" {
		return 0
	}
	return strings.Count(dir, "/") + 1
}

func join(dir, name string) string {
	if dir == "." || dir == "" {
		return name
	}
	return dir + "/" + name
}

// readIgnore reads dir's ignore file, if entries list it as a regular
// file, and adds its rules.
func (ig *Ignore) readIgnore(fsys fs.FS, dir string, entries []fs.DirEntry, files *int) error {
	name := ig.fileName()
	var found fs.DirEntry
	for _, e := range entries {
		if e.Name() == name {
			found = e
			break
		}
	}
	if found == nil || !found.Type().IsRegular() {
		return nil
	}
	path := join(dir, name)
	if l, ok := fsys.(interface {
		Lstat(name string) (fs.FileInfo, error)
	}); ok {
		fi, err := l.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("glob: %s: %w", path, err)
		}
		if !fi.Mode().IsRegular() {
			return nil
		}
	}
	lim := ig.limit()
	*files++
	if *files > lim.maxFiles {
		return &limitError{msg: "more than " + strconv.Itoa(lim.maxFiles) + " ignore files"}
	}
	f, err := fsys.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("glob: %s: %w", path, err)
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil {
		return fmt.Errorf("glob: %s: %w", path, err)
	} else if !fi.Mode().IsRegular() {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, min(lim.maxFileSize, math.MaxInt64-1)+1))
	if err != nil {
		return fmt.Errorf("glob: %s: %w", path, err)
	}
	if int64(len(data)) > lim.maxFileSize {
		return &limitError{msg: path + ": ignore file larger than " + strconv.FormatInt(lim.maxFileSize, 10) + " bytes"}
	}
	return ig.AddFile(dir, path, data)
}

// skipGit reports whether the walkers skip the entry name.
func (ig *Ignore) skipGit(name string, isDir bool) bool {
	return isDir && name == ".git" && !ig.opt.WalkGitDir
}

// addTree reads the ignore files of dir and of the directories below it
// that are not ignored.
func (ig *Ignore) addTree(fsys fs.FS, dir string, files *int) error {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return fmt.Errorf("glob: %s: %w", dir, err)
	}
	if err := ig.readIgnore(fsys, dir, entries, files); err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() || ig.skipGit(e.Name(), true) {
			continue
		}
		child := join(dir, e.Name())
		if r := ig.decide(child, true); r != nil && !r.Negate {
			continue
		}
		if err := ig.addTree(fsys, child, files); err != nil {
			return err
		}
	}
	return nil
}

// walk is Ignore.WalkDir.
func (ig *Ignore) walk(fsys fs.FS, root string, fn fs.WalkDirFunc) error {
	ov := ig.clone()
	info, err := fs.Stat(fsys, root)
	if err != nil {
		err = fn(root, nil, err)
	} else {
		d := fs.FileInfoToDirEntry(info)
		files := 0
		skip, perr := ov.walkParents(fsys, root, &files)
		switch {
		case perr != nil:
			err = fn(root, d, perr)
		case !skip && !ov.Match(root, d.IsDir()):
			err = ov.walkDir(fsys, root, d, fn, &files)
		}
	}
	if err == fs.SkipDir || err == fs.SkipAll {
		return nil
	}
	return err
}

// walkParents reads the ignore files of root's parent directories. It
// reports skip if a parent is ignored or is a skipped ".git".
func (ig *Ignore) walkParents(fsys fs.FS, root string, files *int) (skip bool, err error) {
	if root == "." || !fs.ValidPath(root) {
		return false, nil
	}
	parts := strings.Split(root, "/")
	dir := "."
	for i := 0; ; i++ {
		entries, err := fs.ReadDir(fsys, dir)
		if err != nil {
			return false, fmt.Errorf("glob: %s: %w", dir, err)
		}
		if err := ig.readIgnore(fsys, dir, entries, files); err != nil {
			return false, err
		}
		if i == len(parts)-1 {
			return false, nil
		}
		next := join(dir, parts[i])
		if r := ig.decide(next, true); r != nil && !r.Negate || ig.skipGit(parts[i], true) {
			return true, nil
		}
		dir = next
	}
}

// walkDir is fs.WalkDir's walkDir with ignore rules.
func (ig *Ignore) walkDir(fsys fs.FS, path string, d fs.DirEntry, fn fs.WalkDirFunc, files *int) error {
	if err := fn(path, d, nil); err != nil || !d.IsDir() {
		if err == fs.SkipDir && d.IsDir() {
			err = nil
		}
		return err
	}
	entries, err := fs.ReadDir(fsys, path)
	if err != nil {
		err = fn(path, d, err)
		if err == fs.SkipDir && d.IsDir() {
			err = nil
		}
		if err != nil {
			return err
		}
	}
	if err := ig.readIgnore(fsys, path, entries, files); err != nil {
		// Without this directory's rules nothing in it can be judged:
		// its entries are skipped whatever fn says.
		err = fn(path, d, err)
		if err == fs.SkipDir {
			err = nil
		}
		return err
	}
	for _, e := range entries {
		child := join(path, e.Name())
		if ig.skipGit(e.Name(), e.IsDir()) {
			continue
		}
		if r := ig.decide(child, e.IsDir()); r != nil && !r.Negate {
			continue
		}
		if err := ig.walkDir(fsys, child, e, fn, files); err != nil {
			if err == fs.SkipDir {
				break
			}
			return err
		}
	}
	return nil
}
