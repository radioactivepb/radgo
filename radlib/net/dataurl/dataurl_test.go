package dataurl

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
	"unicode/utf8"
)

func loadCases(t *testing.T, name string) [][]json.RawMessage {
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var cases [][]json.RawMessage
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

func toBytes(t *testing.T, raw json.RawMessage) ([]byte, bool) {
	if string(raw) == "null" {
		return nil, false
	}
	var ints []int
	if err := json.Unmarshal(raw, &ints); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, len(ints))
	for i, v := range ints {
		b[i] = byte(v)
	}
	return b, true
}

// TestWPTDataURLs runs web-platform-tests fetch/data-urls/resources/data-urls.json.
func TestWPTDataURLs(t *testing.T) {
	cases := loadCases(t, "data-urls.json")
	for _, c := range cases {
		var in string
		json.Unmarshal(c[0], &in)
		var wantType *string
		json.Unmarshal(c[1], &wantType)
		d, err := Parse(in)
		if wantType == nil {
			if err == nil {
				t.Errorf("%q: expected failure, got %s", in, d.MIMEType)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		want, _ := toBytes(t, c[2])
		if d.MIMEType.String() != *wantType || !bytes.Equal(d.Body, want) {
			t.Errorf("%q: got %q %v, want %q %v", in, d.MIMEType.String(), d.Body, *wantType, want)
		}
	}
	t.Logf("%d cases", len(cases))
}

// TestWPTBase64 runs fetch/data-urls/resources/base64.json directly against
// forgiving-base64 (the WPT harness does it through data: URLs).
func TestWPTBase64(t *testing.T) {
	for _, c := range loadCases(t, "base64.json") {
		var in string
		json.Unmarshal(c[0], &in)
		want, ok := toBytes(t, c[1])
		// Inputs are JS strings; code points above U+00FF can't be
		// isomorphic-encoded and always fail.
		latin1 := true
		var b []byte
		for _, r := range in {
			if r > 0xff {
				latin1 = false
			}
			b = append(b, byte(r))
		}
		if !utf8.ValidString(in) {
			latin1 = false
		}
		var got []byte
		var err error
		if latin1 {
			got, err = ForgivingBase64Decode(string(b))
		} else {
			err = ErrBase64
		}
		if !ok {
			if err == nil {
				t.Errorf("%q: expected failure, got %v", in, got)
			}
			continue
		}
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%q: got %v %v want %v", in, got, err, want)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add("data:text/html;charset=utf-8;base64,PGI+aGk8L2I+")
	f.Fuzz(func(t *testing.T, s string) { Parse(s) })
}
