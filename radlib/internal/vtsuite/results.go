package main

import (
	"embed"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

//go:embed testdata/*.txt
var testdata embed.FS

// known has, for each test that is not as in the original, the reason.
type known map[string]string

func readResults(suite string) (known, error) {
	b, err := testdata.ReadFile("testdata/" + suite + ".txt")
	if err != nil {
		return nil, err
	}
	return parseResults(string(b))
}

// parseResults reads a file of results: a line with a reason, and below it
// indented lines with the names of the tests. Lines that start with # are
// comments.
func parseResults(text string) (known, error) {
	k, reason := known{}, ""
	for i, l := range strings.Split(text, "\n") {
		switch {
		case l == "" || l[0] == '#':
		case l[0] != '\t':
			reason = l
		case reason == "":
			return nil, fmt.Errorf("line %d: tests without a reason", i+1)
		default:
			for _, name := range strings.Fields(l) {
				if k[name] != "" {
					return nil, fmt.Errorf("line %d: %s is there twice", i+1, name)
				}
				k[name] = reason
			}
		}
	}
	return k, nil
}

// compare returns what is else than k says, a line for each test that only
// matches.
func (k known) compare(all map[string]result, only *regexp.Regexp) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(all)) {
		switch r := all[name]; {
		case !only.MatchString(name):
		case r != pass && k[name] == "":
			out = append(out, fmt.Sprintf("%s now %s", name, r))
		case r == pass && k[name] != "":
			out = append(out, fmt.Sprintf("%s is now right (%s)", name, k[name]))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(k)) {
		if _, ok := all[name]; !ok && only.MatchString(name) {
			out = append(out, fmt.Sprintf("%s did not run (%s)", name, k[name]))
		}
	}
	return out
}
