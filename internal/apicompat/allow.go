package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// allowFile is the default allowlist name, at the module root.
const allowFile = "api-breaks.txt"

// allowEntry is one line of the allowlist:
//
//	<package path> <identifier> [<kind>] | <reason> | <release>
//
// The identifier is a package-level name ("Open"), a member ("Port.Close",
// "Options.BaudRate"), or "-" for the package itself (package-removed).
// Kind is one of the breaking Kind* names, or "*" or omitted for any kind.
// Reason and release are required and free text; the release names the
// version whose notes announce the break ("v0.5.0").
type allowEntry struct {
	Line    int
	Package string
	Ident   string
	Kind    string // "*" for any
	Reason  string
	Release string
	used    bool
}

// breakingKinds are the kinds an allowlist line may name.
var breakingKinds = map[string]bool{
	KindPackageRemoved: true, KindRemoved: true, KindKind: true, KindSignature: true,
	KindType: true, KindFieldType: true, KindReceiver: true, KindMethodAdded: true,
	KindUnderlying: true, KindAlias: true, KindComparable: true, KindConstType: true,
	KindConstValue: true, KindTypeParams: true, KindConstraint: true,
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
	var out []*allowEntry
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) != 3 {
			return nil, fmt.Errorf("%s:%d: want \"<package> <identifier> [<kind>] | <reason> | <release>\"", path, n)
		}
		fields := strings.Fields(parts[0])
		e := &allowEntry{Line: n, Kind: "*",
			Reason: strings.TrimSpace(parts[1]), Release: strings.TrimSpace(parts[2])}
		switch len(fields) {
		case 3:
			e.Kind = fields[2]
			fallthrough
		case 2:
			e.Package, e.Ident = fields[0], fields[1]
		default:
			return nil, fmt.Errorf("%s:%d: want \"<package> <identifier> [<kind>]\" before the first |", path, n)
		}
		if e.Kind != "*" && !breakingKinds[e.Kind] {
			return nil, fmt.Errorf("%s:%d: unknown break kind %q", path, n, e.Kind)
		}
		if e.Reason == "" || e.Release == "" {
			return nil, fmt.Errorf("%s:%d: reason and release must not be empty", path, n)
		}
		out = append(out, e)
	}
	return out, sc.Err()
}

// match returns the first entry allowing the break c, marking it used.
// Every matching entry is marked used, so a duplicate line is not
// reported as unused.
func matchAllow(entries []*allowEntry, c *Change) *allowEntry {
	var first *allowEntry
	for _, e := range entries {
		if e.Package == c.Package && e.Ident == c.Ident && (e.Kind == "*" || e.Kind == c.Kind) {
			e.used = true
			if first == nil {
				first = e
			}
		}
	}
	return first
}
