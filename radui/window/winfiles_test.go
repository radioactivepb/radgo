package window

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf16"
)

// group is a FILEGROUPDESCRIPTORW of files by name; a name ending in "/"
// is a folder.
func group(names ...string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(names)))
	for _, n := range names {
		d := make([]byte, fileDescSize)
		if dir, ok := strings.CutSuffix(n, "/"); ok {
			n = dir
			binary.LittleEndian.PutUint32(d, fdAttributes)
			binary.LittleEndian.PutUint32(d[fileDescAttrs:], fileAttrDir)
		}
		for i, u := range utf16.Encode([]rune(n)) {
			binary.LittleEndian.PutUint16(d[fileDescName+2*i:], u)
		}
		b = append(b, d...)
	}
	return b
}

func planned(t *testing.T, names ...string) []string {
	t.Helper()
	nodes, ok := planDrop(group(names...))
	if !ok {
		return nil
	}
	var out []string
	for _, n := range nodes {
		if n.dir {
			out = append(out, n.path+"/")
		} else {
			out = append(out, n.path)
		}
	}
	return out
}

func TestPlanDrop(t *testing.T) {
	long := strings.Repeat("é", 250)
	for _, c := range []struct {
		in, want []string
	}{
		{[]string{"a.txt"}, []string{"a.txt"}},
		{[]string{"d/", `d\a.txt`, `d\e\/`, `d\e\b.txt`, "c"}, []string{"d/", "d/a.txt", "d/e/", "d/e/b.txt", "c"}},
		{[]string{`d\a`, `D\b`}, []string{"d/", "d/a", "d/b"}},
		{[]string{"a.msg", "A.msg", "a.msg", "a (2).msg"}, []string{"a.msg", "A (2).msg", "a (3).msg", "a (2) (2).msg"}},
		{[]string{"x", `x\y`, `x\z`}, []string{"x", "x (2)/", "x (2)/y", "x (2)/z"}},
		{[]string{`v1.2\a`, "v1.2", "v1.2/"}, []string{"v1.2/", "v1.2/a", "v1 (2).2"}},
		{[]string{"A: minutes.msg", "Re: x?.msg", "a.txt:Zone.Identifier"}, []string{"A_ minutes.msg", "Re_ x_.msg", "a.txt_Zone.Identifier"}},
		{[]string{"CON", "nul.txt", "Com1 .log", "LPT¹", "console.txt", "COM10"}, []string{"_CON", "_nul.txt", "_Com1 .log", "_LPT¹", "console.txt", "COM10"}},
		{[]string{"a. . ", "a", "b\x01\x7f<>\"|*", "evil\u202etxt.exe", "run.exe"}, []string{"a", "a (2)", "b_______", "evil_txt.exe", "run.exe"}},
		{[]string{long + ".pdf"}, []string{long[:2*196] + ".pdf"}},
		// Refused whole.
		{[]string{"ok", `..\a`}, nil},
		{[]string{`a\..\..\b`}, nil},
		{[]string{`a\.. \b`}, nil},
		{[]string{`\windows\x`}, nil},
		{[]string{"/etc/passwd"}, nil},
		{[]string{`\\host\share\x`}, nil},
		{[]string{`C:\x`}, nil},
		{[]string{"c:"}, nil},
		{[]string{`a\\b`}, nil},
		{[]string{`a\`}, nil},
		{[]string{"."}, nil},
		{[]string{" . "}, nil},
		{[]string{""}, nil},
	} {
		if got := planned(t, c.in...); !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.in, got, c.want)
		}
	}
	for _, mem := range [][]byte{nil, {1}, group(), group("a")[:200], binary.LittleEndian.AppendUint32(nil, 1<<31)} {
		if _, ok := planDrop(mem); ok {
			t.Errorf("%d bytes of descriptor taken", len(mem))
		}
	}
	if _, ok := planDrop(group(make([]string, maxVirtualEntries+1)...)); ok {
		t.Error("too many entries taken")
	}
	same := slices.Repeat([]string{"a"}, maxVirtualEntries)
	if got := planned(t, same...); len(got) != maxVirtualEntries || got[999] != "a (1000)" {
		t.Errorf("%d names", len(got))
	}
	deep := make([]string, 30)
	for i := range deep {
		deep[i] = string(rune('A'+i)) + strings.Repeat(`\x`, 100)
	}
	if _, ok := planDrop(group(deep...)); ok {
		t.Error("too many folders implied")
	}
}

// checkDropPlan fails t unless every path of nodes can be written below a
// folder, once, after the folder it is in.
func checkDropPlan(t *testing.T, nodes []dropNode) {
	seen := map[string]bool{"": false}
	dirs := map[string]bool{"": true}
	for _, n := range nodes {
		parent := ""
		parts := strings.Split(n.path, "/")
		if len(parts) > 1 {
			parent = strings.Join(parts[:len(parts)-1], "/")
		}
		if !dirs[parent] || seen[strings.ToUpper(n.path)] {
			t.Fatalf("path %q: no folder before it, or written twice", n.path)
		}
		seen[strings.ToUpper(n.path)] = true
		if n.dir {
			dirs[n.path] = true
		}
		for _, p := range parts {
			if p == "" || p == "." || p == ".." || strings.ContainsAny(p, `\:<>"|?*`) || strings.IndexFunc(p, unicode.IsControl) >= 0 ||
				strings.HasSuffix(p, ".") || strings.HasSuffix(p, " ") || reservedName(p) || utf16Len(p) > 255 {
				t.Fatalf("unsafe part %q of %q", p, n.path)
			}
		}
		if !filepath.IsLocal(n.path) {
			t.Fatalf("path %q is not local", n.path)
		}
	}
}

func FuzzPlanDrop(f *testing.F) {
	f.Add(`a\b.txt`, "a", "CON.x", false)
	f.Add(`..\..\x`, `C:\y`, "z. ", true)
	f.Add("d", `d\e`, "D (2)", true)
	f.Add(strings.Repeat("x", 259), "COM1"+strings.Repeat(" ", 250)+".a", "nul."+strings.Repeat("y", 250), false)
	f.Fuzz(func(t *testing.T, a, b, c string, dir bool) {
		names := []string{a, b, c, a, b}
		if dir {
			names[0] += "/"
		}
		for i, n := range names {
			if u := utf16.Encode([]rune(n)); len(u) > 259 {
				names[i] = string(utf16.Decode(u[:259]))
			}
		}
		if nodes, ok := planDrop(group(names...)); ok {
			checkDropPlan(t, nodes)
		}
	})
}

func FuzzPlanDropBytes(f *testing.F) {
	f.Add(group("a", `b\c`, "d/"))
	f.Fuzz(func(t *testing.T, mem []byte) {
		if nodes, ok := planDrop(mem); ok {
			checkDropPlan(t, nodes)
		}
	})
}

func TestWriteDrop(t *testing.T) {
	nodes, ok := planDrop(group("d/", `d\a`, "b", "c"))
	if !ok {
		t.Fatal("no plan")
	}
	write := func(fail string) func(*os.Root, dropNode) error {
		return func(root *os.Root, n dropNode) error {
			if n.path == fail {
				return errors.New("source failed")
			}
			f, err := root.OpenFile(n.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return err
			}
			_, err = f.Write([]byte{byte(n.index)})
			return errors.Join(err, f.Close())
		}
	}
	d := dropFolder{}
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("TMP", os.Getenv("TMPDIR"))
	dir, err := d.next()
	if err != nil {
		t.Fatal(err)
	}
	top, err := writeDrop(dir, nodes, write(""))
	want := []string{filepath.Join(dir, "d"), filepath.Join(dir, "b"), filepath.Join(dir, "c")}
	if err != nil || !slices.Equal(top, want) {
		t.Fatalf("%q %v, want %q", top, err, want)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "d", "a")); err != nil || !slices.Equal(b, []byte{1}) {
		t.Errorf("d/a: %v %v", b, err)
	}
	dir2, err := d.next()
	if err != nil || dir2 == dir || filepath.Dir(dir2) != d.root {
		t.Fatalf("second folder %q: %v", dir2, err)
	}
	if _, err := writeDrop(dir2, nodes, write("c")); err == nil {
		t.Error("no error for the failed file")
	}
	if _, err := os.Stat(dir2); !os.IsNotExist(err) {
		t.Errorf("the folder of a failed drop is left: %v", err)
	}
	// Cleaned up by the system while the app runs: a new folder.
	if err := os.RemoveAll(d.root); err != nil {
		t.Fatal(err)
	}
	if dir, err := d.next(); err != nil {
		t.Error("after the folder was cleaned up:", err)
	} else if _, err := os.Stat(dir); err != nil {
		t.Error(err)
	}
	root := d.root
	d.remove()
	if _, err := os.Stat(root); !os.IsNotExist(err) || d.root != "" {
		t.Errorf("left %q: %v", root, err)
	}
}

func TestDropBudgetCopy(t *testing.T) {
	// read hands out total bytes, at most step at a time.
	read := func(total, step int) func([]byte) (int, bool, error) {
		return func(buf []byte) (int, bool, error) {
			n := min(total, step, len(buf))
			total -= n
			return n, false, nil
		}
	}
	for _, c := range []struct {
		total, step int
		b           dropBudget
		ok          bool
	}{
		{0, 1, dropBudget{0, 1}, true},
		{200_000, 1 << 20, dropBudget{200_000, 5}, true},
		{200_000, 1 << 20, dropBudget{199_999, 5}, false},
		{100, 1, dropBudget{1000, 50}, false}, // a byte at a time
	} {
		var n countWriter
		err := c.b.copyStream(&n, read(c.total, c.step))
		if (err == nil) != c.ok || c.ok && int(n) != c.total {
			t.Errorf("%d in %d: %d written, %v", c.total, c.step, n, err)
		}
	}
	b := newDropBudget()
	fail := errors.New("read")
	if err := b.copyStream(io.Discard, func([]byte) (int, bool, error) { return 0, false, fail }); !errors.Is(err, fail) {
		t.Errorf("read error: %v", err)
	}
}

type countWriter int

func (c *countWriter) Write(p []byte) (int, error) { *c += countWriter(len(p)); return len(p), nil }

func TestAddFileList(t *testing.T) {
	if got := addFileList([]string{MimeText}, ""); !slices.Equal(got, []string{mimeURIList, MimeText}) {
		t.Errorf("files: %q", got)
	}
	if got := addFileList([]string{MimePNG}, MimePNG); !slices.Equal(got, []string{MimePNG, mimeURIList}) {
		t.Errorf("a picture: %q", got)
	}
}
