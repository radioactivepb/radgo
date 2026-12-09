package main

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// allowFile is the default allowlist name, at the module root.
const allowFile = "api-breaks.txt"

// allowEntry is one line of the allowlist (api-breaks.txt), in the format
// its header comment defines:
//
//	PACKAGE: IDENTIFIER: CHANGE — VERSION — REASON
//
// PACKAGE is the import path below the module root ("." for the root
// package). IDENTIFIER is the exported name, Type.Method or Type.Field for
// members, or "-" for the package itself; several names may be joined by
// " and " or ", ". The separators are ": " (the first two) and " — " (an
// em dash with a space each side). VERSION is the first release with the
// break (v0.5.0); CHANGE and REASON are free text.
//
// A line is either an API line, which allows the checker's breaks of its
// identifiers, or a behaviour-only line, which records a change of
// behaviour or zero value that the checker cannot see. Which one it is
// follows from the CHANGE text (see isAPIChange); behaviour-only lines never
// allow a break and are never reported as unused.
type allowEntry struct {
	Line    int
	Text    string   // the line as written
	Package string   // module-relative, "." for the root
	Idents  []string // at least one
	Change  string
	Version string
	Reason  string
	API     bool // an API line (else behaviour-only)
	used    bool
}

var (
	versionRE = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)
	identSep  = regexp.MustCompile(`\s*,\s*|\s+and\s+`)

	// apiChangeRE recognises the CHANGE text of an API line. It matches
	// the wording api-breaks.txt uses for the breaks this checker reports:
	//   - the words "removed", "unexported" or "renamed" anywhere
	//     ("type removed with its methods ...", "interface removed");
	//   - CHANGE starting with "returns " or "takes " ("returns *Step
	//     instead of *Exe", "takes ...*Step instead of ...Task");
	//   - CHANGE starting with at most one word and then parameter(s),
	//     result(s), field, type, underlying type, value, constraint,
	//     signature, receiver or type parameter(s), followed by "is",
	//     "are", "changed", "tightened" or "became" ("exe parameter is
	//     *Step instead of *Exe", "field type changed", "constraint
	//     tightened");
	//   - CHANGE starting with "became ", "is now a ", "is now an ".
	// Anything else ("zero means ...", "empty values ... are filled",
	// "a malformed value makes Run fail ...") is behaviour-only.
	apiChangeRE = regexp.MustCompile(`\b(removed|unexported|renamed)\b` +
		`|^(returns|takes) ` +
		`|^(\S+ )?(parameters?|results?|field|type|underlying type|value|constraint|signature|receiver|type parameters?) (is|are|changed|tightened|became)\b` +
		`|^(became|is now an?) `)
)

// isAPIChange reports whether an allowlist CHANGE text describes an API
// change (see apiChangeRE).
func isAPIChange(change string) bool {
	return apiChangeRE.MatchString(change)
}

// readAllowlist parses the allowlist at path. A missing file is an empty
// allowlist when mustExist is false. Blank lines and lines starting with
// "#" are ignored; any other malformed line is an error.
func readAllowlist(path string, mustExist bool) ([]*allowEntry, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) && !mustExist {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := []*allowEntry{} // non-nil: the file exists
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		e, err := parseAllowLine(line)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %v", path, n, err)
		}
		e.Line = n
		out = append(out, e)
	}
	return out, sc.Err()
}

const allowFormat = `want "PACKAGE: IDENTIFIER: CHANGE — VERSION — REASON"`

func parseAllowLine(line string) (*allowEntry, error) {
	pkg, rest, ok1 := strings.Cut(line, ": ")
	ident, rest, ok2 := strings.Cut(rest, ": ")
	pkg, ident = strings.TrimSpace(pkg), strings.TrimSpace(ident)
	if !ok1 || !ok2 || pkg == "" || ident == "" || strings.ContainsAny(pkg, " \t") {
		return nil, fmt.Errorf("%s (missing \": \" after PACKAGE or IDENTIFIER)", allowFormat)
	}
	if strings.HasPrefix(pkg, "/") || strings.HasSuffix(pkg, "/") {
		return nil, fmt.Errorf("PACKAGE %q: want a path below the module root, \".\" for the root package", pkg)
	}
	// VERSION is the first " — "-separated part after CHANGE that looks
	// like a version, so CHANGE and REASON may themselves contain " — ".
	parts := strings.Split(rest, " — ")
	vi := -1
	for i := 1; i < len(parts)-1; i++ {
		if versionRE.MatchString(strings.TrimSpace(parts[i])) {
			vi = i
			break
		}
	}
	if vi < 0 {
		return nil, fmt.Errorf("%s (no \" — VERSION — \" with VERSION like v0.5.0)", allowFormat)
	}
	e := &allowEntry{
		Text:    line,
		Package: pkg,
		Change:  strings.TrimSpace(strings.Join(parts[:vi], " — ")),
		Version: strings.TrimSpace(parts[vi]),
		Reason:  strings.TrimSpace(strings.Join(parts[vi+1:], " — ")),
	}
	if e.Change == "" || e.Reason == "" {
		return nil, fmt.Errorf("%s (CHANGE and REASON must not be empty)", allowFormat)
	}
	for _, id := range identSep.Split(ident, -1) {
		if id != "" {
			e.Idents = append(e.Idents, id)
		}
	}
	e.API = isAPIChange(e.Change)
	return e, nil
}

// relPackage returns import path p relative to module mod: "." for the
// module root, the path below it otherwise, or p itself if it is outside.
func relPackage(mod, p string) string {
	if p == mod {
		return "."
	}
	if strings.HasPrefix(p, mod+"/") {
		return p[len(mod)+1:]
	}
	return p
}

// names reports whether e names identifier ident of package pkg (module
// relative).
func (e *allowEntry) names(pkg, ident string) bool {
	if e.Package != pkg {
		return false
	}
	for _, id := range e.Idents {
		if id == ident {
			return true
		}
	}
	return false
}

// matchAllow returns the first API line allowing the break c (any break of
// its package and identifier), marking every matching API line used, so a
// duplicate line is not reported as unused. If no API line matches, hint
// is the first behaviour-only line naming the identifier, if any: the
// report points at it, since it may be an API line worded as behaviour.
func matchAllow(entries []*allowEntry, mod string, c *Change) (allow, hint *allowEntry) {
	pkg := relPackage(mod, c.Package)
	for _, e := range entries {
		if !e.names(pkg, c.Ident) {
			continue
		}
		if e.API {
			e.used = true
			if allow == nil {
				allow = e
			}
		} else if hint == nil {
			hint = e
		}
	}
	if allow != nil {
		hint = nil
	}
	return allow, hint
}
