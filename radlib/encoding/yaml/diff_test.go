package yaml

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

var nonCoreTag = regexp.MustCompile(`!!(set|omap|pairs|binary|timestamp)`)

// TestDiffNpmYAML compares Parse and Unmarshal with the npm "yaml" package
// (YAML 1.2 core schema) on a corpus of mutated yaml-test-suite inputs.
// Set YAML_DIFF to a directory holding in/ (testdata/yamlref/gen.py) and
// ref.jsonl (testdata/yamlref/ref.mjs). Known differences are listed
// below.
func TestDiffNpmYAML(t *testing.T) {
	dir := os.Getenv("YAML_DIFF")
	if dir == "" {
		t.Skip("YAML_DIFF not set")
	}
	f, err := os.Open(filepath.Join(dir, "ref.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<26)
	n, bad, skipped := 0, 0, 0
	for sc.Scan() {
		var r struct {
			F   string
			Ok  bool
			Err string
			V   string
		}
		json.Unmarshal(sc.Bytes(), &r)
		src, _ := os.ReadFile(filepath.Join(dir, "in", r.F))
		n++
		if nonCoreTag.Match(src) || !utf8.Valid(src) {
			skipped++ // npm yaml does not resolve these tags
			continue
		}
		var got []any
		d := NewDecoder(bytes.NewReader(src))
		var err error
		for {
			var v any
			if err = d.Decode(&v); err != nil {
				break
			}
			got = append(got, v)
		}
		if err == io.EOF {
			err = nil
		}
		if err != nil && (strings.Contains(err.Error(), "invalid map key") || hasDirective(src) && r.Ok) {
			skipped++ // Go cannot key a map by a collection; npm tolerates stray directives
			continue
		}
		if err == nil && !r.Ok && (strings.HasPrefix(r.Err, "BLOCK_AS_IMPLICIT_KEY") || strings.HasPrefix(r.Err, "MULTILINE_IMPLICIT_KEY")) {
			skipped++ // "? a\n: b: c" is valid but ": b: c" is not; libyaml and this scanner do not tell them apart
			continue
		}
		if err == nil && !r.Ok && r.Err == "TAB_AS_INDENT" && bytes.ContainsRune(src, '\t') {
			skipped++ // npm yaml rejects tabs after "-" and at the start of a document that the spec allows
			continue
		}
		if knownDiff(err, r.Ok, r.Err, src) {
			skipped++
			continue
		}
		if (err == nil) != r.Ok {
			bad++
			if bad < 400 {
				t.Errorf("%s: ours err=%v, npm yaml ok=%v %s\n%q", r.F, err, r.Ok, r.Err, src)
			}
			continue
		}
		if err != nil {
			continue
		}
		if hasOdd(got) {
			skipped++
			continue
		}
		gj, err := json.Marshal(got)
		if err != nil {
			skipped++ // non-string keys
			continue
		}
		var a, b any
		json.Unmarshal(gj, &a)
		if got == nil {
			a = []any{}
		}
		json.Unmarshal([]byte(r.V), &b)
		if len(got) == 0 && len(b.([]any)) == 1 && b.([]any)[0] == nil {
			skipped++ // npm yaml makes a null document of a lone "..."
			continue
		}
		if !reflect.DeepEqual(a, b) && (sameWithoutNulls(a, b) || bytes.Contains(src, []byte("\\\n"))) {
			skipped++ // npm yaml adds empty documents between "..." markers, and joins lines after "\\" + an empty line
			continue
		}
		if !reflect.DeepEqual(a, b) {
			bad++
			if bad < 400 {
				t.Errorf("%s: values differ\n%q\nours: %s\nnpm:  %s", r.F, src, gj, r.V)
			}
		}
	}
	t.Logf("%d files, %d differences, %d not compared", n, bad, skipped)
}

// hasOdd reports values JSON cannot carry (infinities, NaN), big integers
// JavaScript rounds, and keys JavaScript stringifies.
func hasOdd(v any) bool {
	switch x := v.(type) {
	case float64:
		return math.IsInf(x, 0) || math.IsNaN(x) || math.Abs(x) >= 1<<53
	case int64:
		return x >= 1<<53 || x <= -(1<<53)
	case uint64:
		return true
	case []any:
		for _, e := range x {
			if hasOdd(e) {
				return true
			}
		}
	case map[string]any:
		for _, e := range x {
			if hasOdd(e) {
				return true
			}
		}
	case map[any]any:
		return true
	}
	return false
}

func hasDirective(src []byte) bool {
	return bytes.HasPrefix(src, []byte("%")) || bytes.Contains(src, []byte("\n%"))
}

// knownDiff recognizes the differences reviewed by hand. npm yaml is
// lenient where this package follows the specification (and libyaml):
// verbatim tags and %TAG prefixes with characters that are not URI
// characters, "? key" followed by a sequence entry or mismatched
// indentation, flow content or a closing bracket at the indentation of the
// enclosing block, "k: a: b"-style nested keys after ": ". It is strict
// about tab-only lines where the spec allows them.
func knownDiff(err error, npmOK bool, npmErr string, src []byte) bool {
	if err != nil && npmOK {
		if bytes.Contains(src, []byte("!\n")) {
			return true // properties on one line, an implicit key on the next
		}
		for _, m := range []string{"verbatim tag", "expected whitespace after tag", "expected a tag URI",
			"did not find expected key", "could not find expected ':'", "not indented enough",
			"violates indentation", "invalid %-escape", "defined more than once", "mapping values are not allowed"} {
			if strings.Contains(err.Error(), m) {
				return true
			}
		}
		return false
	}
	if err == nil && !npmOK && bytes.ContainsRune(src, '\t') {
		return npmErr == "BAD_INDENT" || strings.HasPrefix(npmErr, "MISSING_CHAR") || strings.HasPrefix(npmErr, "BAD_INDENT") || strings.HasPrefix(npmErr, "UNEXPECTED")
	}
	return err == nil && !npmOK && (bytes.Contains(src, []byte("- : ")) || bytes.Contains(src, []byte("[: ")))
}

func sameWithoutNulls(a, b any) bool {
	x, ok1 := a.([]any)
	y, ok2 := b.([]any)
	if !ok1 || !ok2 {
		return false
	}
	strip := func(l []any) []any {
		var o []any
		for _, v := range l {
			if v != nil {
				o = append(o, v)
			}
		}
		return o
	}
	return reflect.DeepEqual(strip(x), strip(y))
}
