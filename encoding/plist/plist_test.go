package plist

import (
	"bytes"
	"math"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"
)

var sample = map[string]any{
	"string": "héllo wörld ✓",
	"ascii":  "plain",
	"empty":  "",
	"int":    int64(-42),
	"big":    int64(math.MaxInt64),
	"huge":   uint64(math.MaxUint64),
	"small":  int64(7),
	"real":   3.25,
	"true":   true,
	"false":  false,
	"date":   time.Date(2026, 12, 8, 4, 30, 0, 0, time.UTC),
	"data":   []byte{0, 1, 2, 255},
	"array":  []any{"a", int64(1), []any{}, map[string]any{}},
	"dict":   map[string]any{"nested": map[string]any{"deep": "yes"}},
	"long":   strings.Repeat("x", 300),
	"<&>":    "a < b & c > d",
	"manyarr": func() []any {
		a := make([]any, 20)
		for i := range a {
			a[i] = int64(i * 1000)
		}
		return a
	}(),
}

func TestRoundTrip(t *testing.T) {
	for _, f := range []Format{XML, Binary} {
		b, err := Marshal(sample, f)
		if err != nil {
			t.Fatal(f, err)
		}
		var back any
		got, err := Unmarshal(b, &back)
		if err != nil || got != f {
			t.Fatalf("%v: %v %v", f, got, err)
		}
		if !reflect.DeepEqual(back, any(sample)) {
			t.Errorf("%v round trip:\n%#v", f, back)
		}
	}
}

type info struct {
	Name    string            `plist:"CFBundleName"`
	ID      string            `plist:"CFBundleIdentifier"`
	Version string            `plist:"CFBundleShortVersionString,omitempty"`
	Count   int               `plist:"Count"`
	Ratio   float32           `plist:"Ratio"`
	Flags   []bool            `plist:"Flags"`
	Extra   map[string]string `plist:"Extra,omitempty"`
	Skip    string            `plist:"-"`
	Ptr     *string           `plist:"Ptr,omitempty"`
	Embedded
}

type Embedded struct {
	LSUIElement bool
}

func TestStruct(t *testing.T) {
	in := info{Name: "Example", ID: "org.example.App", Count: 3, Ratio: 0.5, Flags: []bool{true, false},
		Extra: map[string]string{"k": "v"}, Skip: "x", Embedded: Embedded{LSUIElement: true}}
	for _, f := range []Format{XML, Binary} {
		b, err := Marshal(in, f)
		if err != nil {
			t.Fatal(err)
		}
		if f == XML && (bytes.Contains(b, []byte("Skip")) || bytes.Contains(b, []byte("CFBundleShortVersionString")) || !bytes.Contains(b, []byte("<key>LSUIElement</key>"))) {
			t.Errorf("xml:\n%s", b)
		}
		var out info
		if _, err := Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		in.Skip = ""
		if !reflect.DeepEqual(out, in) {
			t.Errorf("%v: %+v", f, out)
		}
		in.Skip = "x"
	}
	var wrong struct{ CFBundleName int }
	b, _ := Marshal(in, XML)
	if _, err := Unmarshal(b, &wrong); err == nil {
		t.Error("string into int accepted")
	}
}

// TestPython cross-checks with Python's plistlib, which reads and writes
// both formats.
func TestPython(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	// On Windows "python3" can be the Microsoft Store alias, which exists
	// but exits with 9009 instead of running Python.
	if err := exec.Command(py, "-I", "-c", "import plistlib").Run(); err != nil {
		t.Skipf("python3 does not run: %v", err)
	}
	dir := t.TempDir()
	for _, f := range []Format{XML, Binary} {
		b, err := Marshal(sample, f)
		if err != nil {
			t.Fatal(err)
		}
		in := dir + "/in.plist"
		os.WriteFile(in, b, 0o644)
		// Python reads ours and writes it back in both formats.
		script := `
import plistlib, sys
with open(sys.argv[1], 'rb') as f: v = plistlib.load(f)
assert v["huge"] == 2**64-1 and v["string"] == "héllo wörld ✓" and v["data"] == b"\x00\x01\x02\xff", v
for name, fmt in (("x", plistlib.FMT_XML), ("b", plistlib.FMT_BINARY)):
    with open(sys.argv[2] + "." + name, 'wb') as f: plistlib.dump(v, f, fmt=fmt, sort_keys=True)
`
		cmd := exec.Command(py, "-I", "-c", script, in, dir+"/out")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: python: %v\n%s", f, err, out)
		}
		for _, ext := range []string{"x", "b"} {
			b, _ := os.ReadFile(dir + "/out." + ext)
			var back any
			if _, err := Unmarshal(b, &back); err != nil {
				t.Fatalf("%s: %v", ext, err)
			}
			// plistlib drops time zones and writes naive UTC dates.
			if !reflect.DeepEqual(back, any(sample)) {
				t.Errorf("python %s:\n%#v", ext, back)
			}
		}
	}
}

func TestUID(t *testing.T) {
	v := map[string]any{"$top": map[string]any{"root": UID(1)}}
	for _, f := range []Format{XML, Binary} {
		b, _ := Marshal(v, f)
		var back any
		Unmarshal(b, &back)
		if !reflect.DeepEqual(back, any(v)) {
			t.Errorf("%v: %#v", f, back)
		}
	}
}

func TestHostile(t *testing.T) {
	// An array that contains itself.
	b := []byte("bplist00\xa1\x00")
	b = append(b, 8) // offset table
	var tr [32]byte
	tr[6], tr[7] = 1, 1
	tr[15] = 1  // one object
	tr[31] = 10 // table at 10
	b = append(b, tr[:]...)
	var v any
	if _, err := Unmarshal(b, &v); err == nil {
		t.Error("cycle accepted")
	}
	deep := strings.Repeat("<array>", 1000) + strings.Repeat("</array>", 1000)
	if _, err := Unmarshal([]byte("<plist>"+deep+"</plist>"), &v); err == nil {
		t.Error("deep nesting accepted")
	}
}

func FuzzUnmarshal(f *testing.F) {
	for _, fm := range []Format{XML, Binary} {
		b, _ := Marshal(sample, fm)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		var v any
		if _, err := Unmarshal(b, &v); err != nil {
			return
		}
		for _, fm := range []Format{XML, Binary} {
			out, err := Marshal(v, fm)
			if err != nil {
				if fm == XML && strings.Contains(err.Error(), "outside the years") {
					continue // binary dates reach year 31,000,000
				}
				if fm == XML && strings.Contains(err.Error(), "which XML cannot hold") {
					continue // binary strings may hold U+0000 and other characters XML cannot (#311)
				}
				t.Fatalf("decoded value doesn't encode: %v", err)
			}
			var back any
			if _, err := Unmarshal(out, &back); err != nil {
				t.Fatalf("re-encoded value doesn't decode: %v", err)
			}
		}
	})
}
