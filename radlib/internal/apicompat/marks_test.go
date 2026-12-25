package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMarks checks the marks on names and the new names of the
// testdata/marks fixture, with its allowlist and accepted names.
func TestMarks(t *testing.T) {
	r := checkDirsAccept(t, "marks", filepath.Join("testdata", "marks", "api-breaks.txt"), filepath.Join("testdata", "marks", "api-new.txt"))
	want := []string{
		// Marked in the old tree: not promised.
		"changed F signature experimental",
		"changed T.A field-type experimental",
		"changed T.B field-type experimental",
		"changed T.C field-type experimental",
		"changed T.D field-type experimental",
		"changed T.M signature experimental",
		"changed V type experimental",
		"changed G1 const-value experimental",
		"changed G2 const-value experimental",
		"changed First const-value experimental",
		"changed Value const-value experimental",
		"changed Box.H removed experimental",
		"changed Box.Get signature experimental",
		"changed Sentence signature experimental",
		"changed Bare signature experimental",
		// A run below a marked line, and where it ends.
		"changed Q const-value experimental",
		"changed R const-value experimental",
		"changed S const-value experimental",
		"changed Run.X field-type experimental",
		"changed Run.Y field-type experimental",
		"changed P const-value break",
		"changed U const-value break",
		"changed Run.Z field-type break",
		// A trailing comment does not head a run.
		"changed Trail.A field-type experimental",
		"changed Trail.A graduated compatible",
		"changed Trail.B field-type break",
		"changed Q graduated compatible",
		"changed R graduated compatible",
		"changed S graduated compatible",
		"changed Run.X graduated compatible",
		"changed Run.Y graduated compatible",
		// The new tree has dropped the marks, which is counted.
		"changed Bare graduated compatible",
		"changed Box graduated compatible",
		"changed F graduated compatible",
		"changed First graduated compatible",
		"changed G1 graduated compatible",
		"changed G2 graduated compatible",
		"changed Marked graduated compatible",
		"changed Sentence graduated compatible",
		"changed T.A graduated compatible",
		"changed T.B graduated compatible",
		"changed T.C graduated compatible",
		"changed T.D graduated compatible",
		"changed T.M graduated compatible",
		"changed V graduated compatible",
		"changed Value graduated compatible",
		// Not marked.
		"changed Unmarked signature break",
		"changed T.E field-type break",
		"changed Second const-value break",
		"changed Prose signature break",
		"changed Named signature break",
		// Marked now: with a break, alone, allowed; a type says it for
		// its members.
		"demoted Changed signature break",
		"demoted Changed demoted break",
		"demoted Alone demoted break",
		"demoted Allowed demoted allowed",
		"demoted T demoted break",
		"demoted Back graduated compatible",
		"demoted Kept graduated compatible",
		// An interface is judged by its own mark.
		"demoted I.N method-added break",
		"demoted J.N method-added experimental",
		"pkgdemoted - demoted break",
		"pkgdemoted G added compatible",
		// New names.
		"added T.Field added accepted",
		"added T.Marked added compatible",
		"added T.Method added new",
		"added Func added new",
		"added MarkedFunc added new",
		"added T.Under added compatible",
		// A type's mark is not its members' elsewhere.
		"leak Win.Name field-type break",
		"leak Win.Close signature break",
		"leak Client.F field-type break",
		"leak Client.M signature break",
		"leak Def.F field-type break",
		"leak Current type break",
		"leak W.X added new",
		"leak W.Go added new",
		// Implementers break when a method of their interface changes,
		// whatever its mark; callers of a removed one took the risk.
		"iface I.B signature break",
		"iface I.Gone removed experimental",
		"iface J.B signature experimental",
		"iface Extra.E signature experimental",
		"iface P.E signature break",
		"iface Q.S signature experimental",
		"iface Sealed.M sealed-method-added new",
		"iface T.Foo added new",
		"stray F signature break",
		"split F signature break",
		// Methods join a sealed interface, and are new names.
		"seal Closed.Added sealed-method-added new",
		"seal Open.Added method-added break",
		"added Const added new",
		"added New added accepted",
		"added Base.Promoted added new",
		"added Outer.Promoted added compatible",
		"added Outer.Seen added new",
		"added Holder.Quiet added compatible",
		"added Target added compatible",
		"added Alias added new",
		// Marked on Linux only, so not marked.
		"added Half added new",
		"late F added new",
		"fresh - package-added accepted",
		"joined New added accepted",
		"joined - graduated compatible",
		"newexp - package-added compatible",
	}
	diffLines(t, summarize(r), want)
	if r.NewNames != 14 || r.Accepted != 4 || r.Graduated != 24 {
		t.Errorf("counts: %d new, %d accepted, %d graduated", r.NewNames, r.Accepted, r.Graduated)
	}
	// "-" does not count for a package that was Stable already.
	var unused []string
	for _, u := range r.UnusedNew {
		unused = append(unused, u.Text)
	}
	if got := strings.Join(unused, "; "); got != "added: -; added: Gone" {
		t.Errorf("unused: %q", got)
	}
	if got := strings.Join(r.BlockMarked, "; "); got != "added: T.Under" {
		t.Errorf("block marked: %q", got)
	}
	var b strings.Builder
	r.hideCompatible()
	r.writeText(&b)
	for _, s := range []string{"NEW, not accepted", "lost its mark", "marked Experimental", "block: added: T.Under", "api-new.txt:", "added: ", "late: F\n", "warning: api-new.txt line"} {
		if !strings.Contains(b.String(), s) {
			t.Errorf("report lacks %q:\n%s", s, b.String())
		}
	}
	if strings.Contains(b.String(), "T.Field") {
		t.Error("-only-breaks lists an accepted name")
	}
}

func TestReadNewNames(t *testing.T) {
	read := func(content string) ([]*newEntry, error) {
		p := filepath.Join(t.TempDir(), "api-new.txt")
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return readNewNames(p, true)
	}
	e, err := read("# c\n\nradui/window: CursorA, T.B\nradlib/app/build: -\n.: Root\n")
	if err != nil || len(e) != 4 || e[1].Name != "T.B" || e[1].Line != 3 || e[2].Name != "-" {
		t.Errorf("good lines: %v %v", e, err)
	}
	for _, bad := range []string{"radui/window CursorA\n", "radui/window: \n", "radui/window: A,\n", "radui/window: A B\n", "radui/: A\n", ": A\n", "p: T.M.N\n", "p: *\n"} {
		if _, err := read(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	missing := filepath.Join(t.TempDir(), "none")
	if e, err := readNewNames(missing, false); err != nil || e != nil {
		t.Errorf("missing, optional: %v %v", e, err)
	}
	if _, err := readNewNames(missing, true); err == nil {
		t.Error("missing, required: no error")
	}
}

// TestRealNewNames keeps the repository's list readable.
func TestRealNewNames(t *testing.T) {
	entries, err := readNewNames(filepath.Join("..", "..", "..", newFile), true)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Package, "radlib/") && !strings.HasPrefix(e.Package, "radui/") {
			t.Errorf("line %d: package %q is under neither radlib/ nor radui/", e.Line, e.Package)
		}
	}
}
