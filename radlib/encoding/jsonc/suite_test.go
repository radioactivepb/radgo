package jsonc

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

// jsoncSuite returns the test_parsing files of JSONTestSuite
// (testdata/JSONTestSuite.tar.gz; see testdata/README.md).
func jsoncSuite(t *testing.T) map[string][]byte {
	t.Helper()
	f, err := os.Open("testdata/JSONTestSuite.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	files := map[string][]byte{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(h.Name, "test_parsing/") || !strings.HasSuffix(h.Name, ".json") {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		files[strings.TrimSuffix(path.Base(h.Name), ".json")] = data
	}
	if len(files) < 300 {
		t.Fatalf("only %d suite files", len(files))
	}
	return files
}

// jsoncAccepts are the n_ files that JSONC accepts, with the reason.
var jsoncAccepts = map[string]string{
	"n_array_extra_comma":                  "trailing comma",
	"n_array_number_and_comma":             "trailing comma",
	"n_object_trailing_comma":              "trailing comma",
	"n_object_trailing_comment":            "comment",
	"n_object_trailing_comment_slash_open": "// comment at end of input",
	"n_structure_object_with_comment":      "comment",
}

var jsoncDupFiles = map[string]bool{
	"y_object_duplicated_key":           true,
	"y_object_duplicated_key_and_value": true,
}

func TestJSONTestSuite(t *testing.T) {
	files := jsoncSuite(t)
	strictDup := &Options{Strict: true, AllowDuplicateKeys: true, MaxDepth: 10000}
	strict := &Options{Strict: true, MaxDepth: 10000}
	def := &Options{MaxDepth: 10000}
	noTrailing := &Options{DisallowTrailingCommas: true, MaxDepth: 10000}
	for name, data := range files {
		switch name[0] {
		case 'y':
			if !strictDup.Valid(data) {
				t.Errorf("%s: strict rejects", name)
			}
			var got, want any
			if err := strictDup.Unmarshal(data, &got); err != nil {
				t.Errorf("%s: %v", name, err)
			} else if json.Unmarshal(data, &want) == nil && !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %v, encoding/json %v", name, got, want)
			}
			for _, o := range []*Options{strict, def} {
				err := o.Unmarshal(data, new(any))
				if jsoncDupFiles[name] {
					if !errors.Is(err, ErrDuplicateKey) {
						t.Errorf("%s: %v, want ErrDuplicateKey", name, err)
					}
				} else if err != nil {
					t.Errorf("%s with %+v: %v", name, *o, err)
				}
			}
		case 'n':
			if strictDup.Valid(data) {
				t.Errorf("%s: strict accepts", name)
			}
			_, listed := jsoncAccepts[name]
			if def.Valid(data) != listed {
				t.Errorf("%s: JSONC accepts %v, listed %v", name, def.Valid(data), listed)
			}
			trailing := listed && jsoncAccepts[name] == "trailing comma"
			if noTrailing.Valid(data) != (listed && !trailing) {
				t.Errorf("%s: DisallowTrailingCommas accepts %v", name, noTrailing.Valid(data))
			}
		case 'i':
			// Our decisions: valid UTF-8 required; a BOM is JSONC only;
			// lone surrogate escapes and huge numbers are grammatical.
			want := utf8.Valid(data) && !strings.Contains(name, "UTF-16") && !strings.Contains(name, "utf16")
			if strings.Contains(name, "BOM") || strings.HasPrefix(string(data), "\xef\xbb\xbf") {
				if strictDup.Valid(data) {
					t.Errorf("%s: strict accepts a BOM", name)
				}
				if !def.Valid(data) && want {
					t.Errorf("%s: JSONC rejects", name)
				}
				continue
			}
			if name == "i_structure_500_nested_arrays" {
				if (&Options{}).Valid(data) != true {
					t.Errorf("%s: 500 levels rejected by default", name)
				}
				continue
			}
			if got := strictDup.Valid(data); got != want {
				t.Errorf("%s: strict accepts %v, want %v", name, got, want)
			}
		}
	}
}

func FuzzStrictVsJSON(f *testing.F) {
	for _, data := range []string{`{"a":[1,2,{"b":null}]}`, `[1e400]`, `"\ud800"`, `{"a":1,"a":2}`, `[1,]`, ` 0 `} {
		f.Add([]byte(data))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		if !utf8.Valid(src) {
			return
		}
		strict := &Options{Strict: true, AllowDuplicateKeys: true, MaxDepth: 10000}
		if got, want := strict.Valid(src), json.Valid(src); got != want {
			t.Fatalf("Valid %v, json.Valid %v", got, want)
		}
		if !json.Valid(src) {
			return
		}
		var got, want any
		gerr := (&Options{AllowDuplicateKeys: true, MaxDepth: 10000}).Unmarshal(src, &got)
		werr := json.Unmarshal(src, &want)
		if (gerr == nil) != (werr == nil) || gerr == nil && !reflect.DeepEqual(got, want) {
			t.Fatalf("Unmarshal %v %v, json %v %v", got, gerr, want, werr)
		}
		var de *DecodeError
		if errors.As(gerr, &de) && de.Offset >= 0 {
			if c := src[de.Offset]; !strings.ContainsRune(`{["-0123456789tfn`, rune(c)) {
				t.Fatalf("DecodeError offset %d at %q", de.Offset, c)
			}
		}
	})
}

// TestNodeJSONCParser runs the parse cases of microsoft/node-jsonc-parser
// (testdata/jsonc-parser-cases.json, extracted by gen_jsonc_cases.mjs).
// Its default rejects trailing commas; ours accepts them, so a case with
// no allowTrailingComma runs with DisallowTrailingCommas.
func TestNodeJSONCParser(t *testing.T) {
	data, err := os.ReadFile("testdata/jsonc-parser-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Input   string
		Valid   bool
		Value   any
		Options struct {
			DisallowComments   bool
			AllowTrailingComma bool
			AllowEmptyContent  bool
		}
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 50 {
		t.Fatalf("%d cases", len(cases))
	}
	for _, c := range cases {
		o := &Options{
			Strict:                 c.Options.DisallowComments,
			DisallowTrailingCommas: !c.Options.AllowTrailingComma,
			AllowEmpty:             c.Options.AllowEmptyContent,
		}
		if c.Options.DisallowComments && c.Options.AllowTrailingComma {
			t.Fatalf("%q: no Options for comments off with trailing commas", c.Input)
		}
		var v any
		err := o.Unmarshal([]byte(c.Input), &v)
		if (err == nil) != c.Valid {
			t.Errorf("%q with %+v: %v, node-jsonc-parser valid=%v", c.Input, *o, err, c.Valid)
			continue
		}
		if c.Valid && !reflect.DeepEqual(v, c.Value) {
			t.Errorf("%q: %v, node-jsonc-parser %v", c.Input, v, c.Value)
		}
	}
}
