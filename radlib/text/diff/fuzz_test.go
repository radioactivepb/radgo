package diff

import (
	"bytes"
	"errors"
	"testing"
)

func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"--- a\n+++ b\n@@ -1,2 +1,2 @@ s\n x\n-y\n+z\n\\ No newline at end of file\n",
		"diff --git a/x b/x\nnew file mode 100644\nindex 0000000..1111111\n--- /dev/null\n+++ b/x\n@@ -0,0 +1 @@\n+x\n",
		"diff --git \"a/q\\\"\" b/s p\nold mode 100644\nnew mode 100755\nsimilarity index 5%\nrename from x\nrename to y\nX-Unknown: 1\n--- \"a/q\\\"\"\n+++ b/s p\t\n@@ -1 +1 @@\n-a\n+b\n-- \n2.43.0\n",
		"  --- a\r\n  +++ b\r\n  @@ -1 +1 @@\r\n  -a\r\n  +b\r\n",
		"Binary files a and b differ\n",
		"diff --git a/b b/b\nGIT binary patch\nliteral 3\nKcmZ?b00001\n\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := Parse(data, &ParseOptions{MaxSize: 1 << 16})
		if err != nil {
			var se *SyntaxError
			if !errors.As(err, &se) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("unexpected error type %T: %v", err, err)
			}
			return
		}
		for _, fp := range p.Files {
			if fp.Git && fp.empty() {
				return // writes nothing, like git; not a round trip
			}
		}
		var b bytes.Buffer
		if _, err := p.WriteTo(&b); err != nil {
			t.Fatalf("parsed patch does not write: %v", err)
		}
		q, err := Parse(b.Bytes(), nil)
		if err != nil {
			t.Fatalf("written patch does not parse: %v\n%q", err, b.String())
		}
		if q.String() != b.String() {
			t.Fatalf("not stable:\n%q\n%q", b.String(), q.String())
		}
		for _, fp := range p.Files {
			_ = fp.Reverse().String()
			fp.Path(1)
			for _, h := range fp.Hunks {
				h.SideBySide()
			}
		}
	})
}

func FuzzDiffApply(f *testing.F) {
	f.Add([]byte("a\nb\nc\n"), []byte("a\nB\nc"), uint8(0))
	f.Add([]byte("x\r\ny\n"), []byte("y\nx\r\n"), uint8(3))
	f.Add([]byte("The quick brown fox"), []byte("The quick red fox"), uint8(1))
	f.Fuzz(func(t *testing.T, a, b []byte, flags uint8) {
		if len(a) > 4096 || len(b) > 4096 {
			return
		}
		uo := &UnifiedOptions{Context: int(flags % 4), Git: flags&8 != 0, NoContext: flags&16 != 0}
		uo.MaxCost = 1 + int(flags>>5)*4
		fp, err := Unified("a/x", "b/x", a, b, uo)
		if err != nil {
			t.Fatal(err)
		}
		p, err := Parse([]byte(fp.String()), nil)
		if err != nil {
			t.Fatalf("Parse: %v\n%s", err, fp)
		}
		if len(fp.Hunks) == 0 {
			return
		}
		strict := &ApplyOptions{NoFuzz: true, NoOffset: true}
		res, err := Apply(a, p.Files[0], strict)
		if err != nil || !bytes.Equal(res.Text, b) {
			t.Fatalf("Apply: %v %+v", err, res)
		}
		res, err = Apply(b, p.Files[0], &ApplyOptions{NoFuzz: true, NoOffset: true, Reverse: true})
		if err != nil || !bytes.Equal(res.Text, a) {
			t.Fatalf("Apply reversed: %v", err)
		}
		for u := Lines; u <= Bytes; u++ {
			s, err := Text(a, b, u, nil)
			if err != nil {
				t.Fatal(err)
			}
			var out []byte
			for _, e := range s.Edits {
				switch e.Op {
				case Equal:
					out = append(out, a[e.AStart:e.AEnd]...)
				case Insert:
					out = append(out, b[e.BStart:e.BEnd]...)
				}
			}
			if !bytes.Equal(out, b) {
				t.Fatalf("Text unit %v does not rebuild b", u)
			}
		}
	})
}

func FuzzApply(f *testing.F) {
	f.Add([]byte("--- f\n+++ f\n@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n"), []byte("h\na\nb\nc\n"), uint8(2))
	f.Add([]byte("--- f\n+++ f\n@@ -2,2 +2,1 @@\n a\n-b\n@@ -9 +8,2 @@\n x\n+y\n"), []byte("a\nb\nx\n"), uint8(7))
	// #567: a hunk far past the text, reversed, fuzz 3.
	f.Add([]byte("--- 0\n+++ 0\n@@ -1 +600000000 @@\n "), []byte(""), uint8(7))
	f.Fuzz(func(t *testing.T, patch, text []byte, flags uint8) {
		p, err := Parse(patch, &ParseOptions{MaxSize: 1 << 14})
		if err != nil || len(p.Files) == 0 || p.Files[0].Binary {
			return
		}
		fp := p.Files[0]
		o := &ApplyOptions{Fuzz: int(flags % 4), NoFuzz: flags%4 == 0, Reverse: flags&4 != 0,
			IgnoreBlanks: flags&8 != 0, NoOffset: flags&16 != 0, MaxWork: 1 << 16}
		res, err := Apply(text, fp, o)
		if res == nil {
			if !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrInvalid) {
				t.Fatalf("Apply: %v", err)
			}
			return
		}
		applied := 0
		for i, h := range res.Hunks {
			if h.Applied {
				applied++
				if h.Fuzz > o.Fuzz && !o.NoFuzz || o.NoFuzz && h.Fuzz != 0 || o.NoOffset && h.Offset != 0 && i == 0 {
					t.Fatalf("hunk %d: %+v with %+v", i, h, o)
				}
			}
		}
		var rej *RejectError
		if errors.As(err, &rej) {
			if len(rej.Hunks)+applied != len(fp.Hunks) {
				t.Fatalf("reject count %v, applied %d of %d", rej.Hunks, applied, len(fp.Hunks))
			}
			r := res.Rejects(fp)
			if r == nil || len(r.Hunks) != len(rej.Hunks) {
				t.Fatalf("Rejects: %v", r)
			}
		} else if err != nil {
			t.Fatal(err)
		} else if applied != len(fp.Hunks) {
			t.Fatal("nil error with unapplied hunks")
		}
	})
}

// A lone carriage return in a section line made a patch that could not be
// written (found by FuzzDiffApply).
func TestSectionWithCarriageReturn(t *testing.T) {
	fp, err := Unified("a/x", "b/x", []byte("q\rx\n"), []byte("q\rx\n\r"), &UnifiedOptions{Git: true, NoContext: true})
	if err != nil {
		t.Fatal(err)
	}
	p, err := Parse([]byte(fp.String()), nil)
	if err != nil || len(p.Files) != 1 || p.Files[0].Hunks[0].Section != "q" {
		t.Fatalf("%q: %v", fp.String(), err)
	}
}
