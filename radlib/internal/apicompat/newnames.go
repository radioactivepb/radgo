package main

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// newFile is the default name of the list of accepted new names, at the
// module root.
const newFile = "api-new.txt"

// newEntry is one name of api-new.txt, whose lines are
//
//	PACKAGE: NAME[, NAME...]
//
// PACKAGE as in api-breaks.txt. NAME is an exported name (Type.Method or
// Type.Field for a member of a type that was released before), or "-" for
// every new name of a package that is new or was Experimental. The line of
// a new type covers its fields and methods.
type newEntry struct {
	Line          int
	Package, Name string
	used          bool
}

var newNameRE = regexp.MustCompile(`^(-|[\p{L}_][\p{L}\p{N}_]*(\.[\p{L}_][\p{L}\p{N}_]*)?)$`)

// readNewNames parses the list at path. A missing file is an empty list
// when mustExist is false. Blank lines and lines starting with "#" are
// ignored; any other malformed line is an error.
func readNewNames(path string, mustExist bool) ([]*newEntry, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) && !mustExist {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []*newEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		pkg, names, ok := strings.Cut(line, ": ")
		if !ok || pkg == "" || strings.ContainsAny(pkg, " \t") || strings.HasPrefix(pkg, "/") || strings.HasSuffix(pkg, "/") {
			return nil, fmt.Errorf("%s:%d: want \"PACKAGE: NAME[, NAME...]\"", path, n)
		}
		for name := range strings.SplitSeq(names, ",") {
			name = strings.TrimSpace(name)
			if !newNameRE.MatchString(name) {
				return nil, fmt.Errorf("%s:%d: %q is not a name, Type.Member or \"-\"", path, n, name)
			}
			out = append(out, &newEntry{Line: n, Package: pkg, Name: name})
		}
	}
	return out, sc.Err()
}

// listedName returns the entry that names ident of package pkg itself, not
// by "-", and marks it used; or nil.
func listedName(entries []*newEntry, pkg, ident string) *newEntry {
	var found *newEntry
	for _, e := range entries {
		if e.Package == pkg && e.Name == ident {
			e.used, found = true, e
		}
	}
	return found
}

// accepts reports whether an entry accepts the new name ident of package
// pkg (module relative), and marks every such entry used. whole says that
// the package is new or was Experimental, so that "-" counts.
func accepts(entries []*newEntry, pkg, ident string, whole bool) bool {
	ok := false
	for _, e := range entries {
		if e.Package == pkg && (e.Name == ident || e.Name == "-" && whole) {
			e.used, ok = true, true
		}
	}
	return ok
}
