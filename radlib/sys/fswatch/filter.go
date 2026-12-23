package fswatch

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// ignoreRule is one compiled Ignore pattern.
type ignoreRule struct {
	elems    []string // pattern elements; "**" matches any number of them
	anchored bool     // matched against the whole relative path, not one name
	dirOnly  bool     // the pattern ended in '/'
}

// compileIgnore checks and splits Ignore patterns.
func compileIgnore(pats []string) ([]ignoreRule, error) {
	var rules []ignoreRule
	for _, pat := range pats {
		r, ok := compileRule(pat)
		if !ok {
			return nil, fmt.Errorf("fswatch: ignore pattern %q: %w", pat, path.ErrBadPattern)
		}
		rules = append(rules, r)
	}
	return rules, nil
}

func compileRule(pat string) (ignoreRule, bool) {
	var r ignoreRule
	p := pat
	if strings.HasSuffix(p, "/") {
		r.dirOnly = true
		p = strings.TrimRight(p, "/")
	}
	if strings.HasPrefix(p, "/") {
		r.anchored = true
		p = strings.TrimLeft(p, "/")
	}
	if strings.Contains(p, "/") {
		r.anchored = true
	}
	for _, e := range strings.Split(p, "/") {
		switch {
		case e == "":
			continue // "a//b" is "a/b"
		case strings.Trim(e, "*") == "" && len(e) > 1:
			e = "**"
		default:
			if _, err := path.Match(e, ""); err != nil {
				return r, false
			}
		}
		r.elems = append(r.elems, e)
	}
	if len(r.elems) == 0 {
		return r, false // "", "/" and the like match nothing useful
	}
	if !r.anchored && r.elems[0] == "**" {
		r.anchored = true // "**" alone: everything
	}
	return r, true
}

// prefixes reports, for each k from 0 to len(names), whether the rule's
// elements match names[:k]. A trailing "**" needs at least one name, so
// "x/**" matches what is inside x but not x itself.
func (r ignoreRule) prefixes(names []string) []bool {
	// prev[j]: elems[:i-1] match names[:j]; cur[j]: elems[:i] match names[:j].
	prev := make([]bool, len(names)+1)
	cur := make([]bool, len(names)+1)
	prev[0] = true
	for i, e := range r.elems {
		last := i == len(r.elems)-1
		for j := range cur {
			switch {
			case e == "**" && last:
				cur[j] = j > 0 && (prev[j-1] || cur[j-1])
			case e == "**":
				cur[j] = prev[j] || (j > 0 && cur[j-1])
			default:
				cur[j] = j > 0 && prev[j-1] && elemMatch(e, names[j-1])
			}
		}
		prev, cur = cur, prev
	}
	return prev
}

func elemMatch(pat, name string) bool {
	ok, _ := path.Match(pat, name)
	return ok
}

// matches reports whether the rule ignores names (a relative path split at
// '/'), whose last element is a directory when isDir is set, or one of the
// directories that contain it.
func (r ignoreRule) matches(names []string, isDir bool) bool {
	if !r.anchored {
		for k, n := range names {
			if (!r.dirOnly || isDir || k < len(names)-1) && elemMatch(r.elems[0], n) {
				return true
			}
		}
		return false
	}
	m := r.prefixes(names)
	for k := 1; k <= len(names); k++ {
		if m[k] && (!r.dirOnly || isDir || k < len(names)) {
			return true
		}
	}
	return false
}

// coversInside reports whether the rule ignores everything inside the
// directory names, because its last element matches any name ("x/**",
// "x/*").
func (r ignoreRule) coversInside(names []string) bool {
	n := len(r.elems)
	if !r.anchored || n < 2 || strings.Trim(r.elems[n-1], "*") != "" {
		return false
	}
	head := ignoreRule{elems: r.elems[:n-1], anchored: true}
	return head.prefixes(names)[len(names)]
}

// Ignore adds patterns of paths whose events are dropped; see "Ignoring
// paths" in the package doc. Call it before Add and AddRecursive:
// patterns apply to events from then on, and directories that
// AddRecursive watched before stay watched (their events are dropped).
// Patterns cannot be taken back. A malformed or empty pattern is an error
// wrapping path.ErrBadPattern, and then none of the patterns is added.
func (w *Watcher) Ignore(patterns ...string) error {
	rules, err := compileIgnore(patterns)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return ErrClosed
	}
	w.ignore = append(w.ignore, rules...)
	return nil
}

// ignoreInput returns the Ignore rules and p relative to the closest
// watched path that contains it, split at separators. names is nil when
// there are no rules, or p is itself a watched path or not inside one.
func (w *Watcher) ignoreInput(p string) (rules []ignoreRule, names []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.ignore) == 0 || w.roots[p] {
		return nil, nil
	}
	best := ""
	for r := range w.roots {
		if len(r) > len(best) && below(p, r) {
			best = r
		}
	}
	if best == "" {
		return nil, nil
	}
	rel := strings.TrimLeft(filepath.ToSlash(p[len(best):]), "/")
	return w.ignore, strings.Split(rel, "/")
}

// ignored reports whether the Ignore patterns drop the events of p.
func (w *Watcher) ignored(p string, isDir bool) bool {
	rules, names := w.ignoreInput(p)
	for _, r := range rules {
		if r.matches(names, isDir) {
			return true
		}
	}
	return false
}

// skipDir reports whether the directory p need not be watched below a
// recursive root, because it and everything in it is ignored.
func (w *Watcher) skipDir(p string) bool {
	rules, names := w.ignoreInput(p)
	for _, r := range rules {
		if r.matches(names, true) || r.coversInside(names) {
			return true
		}
	}
	return false
}

// Suppress drops the events for path that the watcher receives within d
// from now, so that an application does not react to its own write. Call
// it just before writing. path is compared with the Name of events after
// filepath.Clean, and also as an absolute path, so a relative and an
// absolute spelling of one path match; another path to the same file,
// such as a symbolic link, does not. A later call for the same path
// replaces the earlier one; d of zero or less ends the suppression. See
// "Own writes" in the package doc.
func (w *Watcher) Suppress(path string, d time.Duration) {
	path = filepath.Clean(path)
	keys := []string{path}
	if abs, err := filepath.Abs(path); err == nil && abs != path {
		keys = append(keys, abs)
	}
	now := time.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	for k, until := range w.suppress {
		if !now.Before(until) {
			delete(w.suppress, k)
		}
	}
	for _, k := range keys {
		if d > 0 {
			w.suppress[k] = now.Add(d)
		} else {
			delete(w.suppress, k)
		}
	}
}

// suppressed reports whether an event for p falls under Suppress.
func (w *Watcher) suppressed(p string) bool {
	w.mu.Lock()
	n := len(w.suppress)
	w.mu.Unlock()
	if n == 0 {
		return false
	}
	keys := []string{p}
	if !filepath.IsAbs(p) {
		if abs, err := filepath.Abs(p); err == nil {
			keys = append(keys, abs)
		}
	}
	now := time.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, k := range keys {
		if until, ok := w.suppress[k]; ok {
			if now.Before(until) {
				return true
			}
			delete(w.suppress, k)
		}
	}
	return false
}
