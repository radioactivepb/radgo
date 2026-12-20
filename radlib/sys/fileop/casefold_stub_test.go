package fileop

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Default-run stand-ins for a case-insensitive destination (review of
// fix/fileop-bughunt, S1 and N2). Only the destination lookup in place
// (lstatDest) is replaced: a name that does not exist is found under a
// listed name that differs only by letter case, as on APFS, NTFS or
// exFAT. With stable false the item found that way has another identity,
// as on FUSE file systems that number items per name, so ours has to use
// its metadata fallback.

// needExactNames skips the test when dir's file system folds letter case
// or Unicode normalisation (Windows, macOS), where the sources the
// stand-ins need cannot exist side by side.
func needExactNames(t *testing.T, dir string) {
	t.Helper()
	if foldsNames(t, dir) {
		t.Skip("the temporary folder folds names; the stand-in needs exact names")
	}
}

// foldsNames reports whether dir's file system finds a name under another
// letter case or Unicode normalisation, by writing a probe file there.
func foldsNames(t *testing.T, dir string) bool {
	t.Helper()
	for _, pair := range [][2]string{{"a", "A"}, {"caf\u00e9", "cafe\u0301"}} {
		p := filepath.Join(dir, pair[0])
		write(t, p, "")
		_, err := os.Lstat(filepath.Join(dir, pair[1]))
		os.Remove(p)
		if err == nil {
			return true
		}
	}
	return false
}

// foreign hides an item's identity from os.SameFile.
type foreign struct{ fs.FileInfo }

func caseFoldLookups(t *testing.T, stable bool) {
	t.Helper()
	foldLookups(t, stable, strings.EqualFold)
}

// foldLookups is caseFoldLookups with the file system's name match.
func foldLookups(t *testing.T, stable bool, same func(a, b string) bool) {
	t.Helper()
	lstatDest = func(p string) (fs.FileInfo, error) {
		fi, err := os.Lstat(p)
		if !errors.Is(err, fs.ErrNotExist) {
			return fi, err
		}
		ents, rerr := os.ReadDir(filepath.Dir(p))
		if rerr != nil {
			return nil, err
		}
		base := filepath.Base(p)
		for _, e := range ents {
			if e.Name() != base && same(e.Name(), base) {
				fi, ferr := os.Lstat(filepath.Join(filepath.Dir(p), e.Name()))
				if ferr != nil || stable {
					return fi, ferr
				}
				return foreign{fi}, nil
			}
		}
		return nil, err
	}
	t.Cleanup(func() { lstatDest = os.Lstat })
}

// S1: once the call has made a folder (or a file) in the destination, a
// case-variant conflict with an existing item there is still a conflict
// with the user's item: OnConflict is asked and Replace merges, with
// stable identities or without.
func TestCaseFoldExistingItemIsAsked(t *testing.T) {
	for _, stable := range []bool{true, false} {
		for _, move := range []bool{false, true} {
			caseFoldLookups(t, stable)
			d := t.TempDir()
			needExactNames(t, d)
			write(t, filepath.Join(d, "dst/Photos/old.jpg"), "old")
			write(t, filepath.Join(d, "dst/Notes.txt"), "1234")
			write(t, filepath.Join(d, "x/Docs/a"), "a")
			write(t, filepath.Join(d, "x/a.txt"), "abcd")
			write(t, filepath.Join(d, "y/photos/new.jpg"), "new")
			write(t, filepath.Join(d, "y/notes.txt"), "wxyz")
			// The new file a.txt looks like the user's Notes.txt.
			mt := time.Unix(1700000000, 0)
			for _, p := range []string{"dst/Notes.txt", "x/a.txt", "y/notes.txt"} {
				os.Chtimes(filepath.Join(d, p), mt, mt)
			}
			var asked []string
			opt := &Options{OnConflict: func(dst string, _ bool) (Resolution, bool) {
				asked = append(asked, filepath.Base(dst))
				return Replace, false
			}}
			srcs := []string{filepath.Join(d, "x/Docs"), filepath.Join(d, "x/a.txt"),
				filepath.Join(d, "y/photos"), filepath.Join(d, "y/notes.txt")}
			if err := run(bg, move, srcs, filepath.Join(d, "dst"), opt); err != nil {
				t.Fatalf("stable=%v move=%v: %v", stable, move, err)
			}
			if want := []string{"photos", "notes.txt"}; !reflect.DeepEqual(asked, want) {
				t.Errorf("stable=%v move=%v: asked about %v, want %v", stable, move, asked, want)
			}
			// The stand-in writes on a case-sensitive file system, so
			// the replaced file appears under the new name; what matters
			// is that nothing was numbered.
			got := names(t, filepath.Join(d, "dst"))
			for _, n := range got {
				if strings.Contains(n, "(2)") {
					t.Errorf("stable=%v move=%v: dst holds %v", stable, move, got)
				}
			}
			if want := []string{"new.jpg", "old.jpg"}; !reflect.DeepEqual(names(t, filepath.Join(d, "dst/Photos")), want) {
				t.Errorf("stable=%v move=%v: Photos holds %v, want %v", stable, move, names(t, filepath.Join(d, "dst/Photos")), want)
			}
			noLeftovers(t, d)
		}
	}
}

// H1 through the fallback: without stable identities, "Readme" is found
// as the "README" this call just wrote, so it is kept and the second
// source is numbered; folders "Sub" and "sub" merging into an existing
// "sub" meet as one folder (mergeTarget), so neither x replaces the
// other.
func TestCaseFoldFallback(t *testing.T) {
	for _, move := range []bool{false, true} {
		caseFoldLookups(t, false)
		d := t.TempDir()
		needExactNames(t, d)
		write(t, filepath.Join(d, "src/P/README"), "upper")
		write(t, filepath.Join(d, "src/P/Readme"), "lower")
		write(t, filepath.Join(d, "src/P/Sub/x"), "upper x")
		write(t, filepath.Join(d, "src/P/sub/x"), "lower x")
		write(t, filepath.Join(d, "dst/P/sub/old"), "old")
		if err := run(bg, move, []string{filepath.Join(d, "src/P")}, filepath.Join(d, "dst"), answer(Replace, true)); err != nil {
			t.Fatalf("move=%v: %v", move, err)
		}
		want := map[string]string{
			"README": "upper", "Readme (2)": "lower",
			"sub/old": "old", "sub/x": "upper x", "sub/x (2)": "lower x",
		}
		for p, c := range want {
			if _, err := os.Lstat(filepath.Join(d, "dst/P", p)); err != nil {
				t.Errorf("move=%v: %s missing; dst/P holds %v", move, p, names(t, filepath.Join(d, "dst/P")))
			} else if got := read(t, filepath.Join(d, "dst/P", p)); got != c {
				t.Errorf("move=%v: %s=%q, want %q", move, p, got, c)
			}
		}
		if got := names(t, filepath.Join(d, "dst/P")); len(got) != 3 {
			t.Errorf("move=%v: dst/P holds %v", move, got)
		}
		noLeftovers(t, d)
	}
}

// S2: Move of a link to a folder and something reached through it does
// not report success while leaving that item behind; nor does Move of a
// folder and an item reached through a link inside it.
func TestMoveSourceThroughLink(t *testing.T) {
	for _, tc := range []struct{ first, second string }{
		{"link", "link/x"},
		{"a", "a/l/x"},
	} {
		d := t.TempDir()
		needExactNames(t, d)
		write(t, filepath.Join(d, "real/x"), "x")
		write(t, filepath.Join(d, "a/f"), "f")
		if err := os.Symlink(filepath.Join(d, "real"), filepath.Join(d, "link")); err != nil {
			t.Skip("no symbolic links here:", err)
		}
		if err := os.Symlink(filepath.Join(d, "real"), filepath.Join(d, "a/l")); err != nil {
			t.Fatal(err)
		}
		os.Mkdir(filepath.Join(d, "dst"), 0o755)
		srcs := []string{filepath.Join(d, tc.first), filepath.Join(d, tc.second)}
		err := Move(bg, srcs, filepath.Join(d, "dst"), nil)
		_, xerr := os.Lstat(filepath.Join(d, "dst/x"))
		if err == nil && xerr != nil {
			t.Errorf("%s, %s: nil error but x not moved", tc.first, tc.second)
		}
		if got := read(t, filepath.Join(d, "dst", tc.first, map[string]string{"link": "x", "a": "f"}[tc.first])); got == "" {
			t.Errorf("%s not moved", tc.first)
		}
	}
}

// H1 with Unicode normalisation (macOS): "café" written precomposed (NFC)
// and then decomposed (NFD) are one name to the destination; the second
// is numbered, found by identity.
func TestNormalisationFoldStandIn(t *testing.T) {
	nfd := func(s string) string { return strings.ReplaceAll(s, "\u00e9", "e\u0301") }
	foldLookups(t, true, func(a, b string) bool { return nfd(a) == nfd(b) })
	d := t.TempDir()
	needExactNames(t, d)
	nfc, dec := "caf\u00e9", "cafe\u0301"
	write(t, filepath.Join(d, "src/P", nfc), "nfc")
	write(t, filepath.Join(d, "src/P", dec), "nfd")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	if err := Copy(bg, []string{filepath.Join(d, "src/P")}, filepath.Join(d, "dst"), nil); err != nil {
		t.Fatal(err)
	}
	// ReadDir order: the decomposed name sorts first.
	first, second := dec, nfc
	if got := read(t, filepath.Join(d, "dst/P", first)); got != "nfd" {
		t.Errorf("%q=%q; dst/P holds %q", first, got, names(t, filepath.Join(d, "dst/P")))
	}
	if got := read(t, filepath.Join(d, "dst/P", second+" (2)")); got != "nfc" {
		t.Errorf("%q=%q; dst/P holds %q", second+" (2)", got, names(t, filepath.Join(d, "dst/P")))
	}
}

// S1 on a case-sensitive destination: the user's "Readme" is listed under
// its own name, so it is asked about even though this call has just
// written a "README" that looks the same.
func TestCaseSensitiveExistingVariantIsAsked(t *testing.T) {
	d := t.TempDir()
	needExactNames(t, d)
	write(t, filepath.Join(d, "dst/Readme"), "same")
	write(t, filepath.Join(d, "a/README"), "same")
	write(t, filepath.Join(d, "b/Readme"), "new!")
	mt := time.Unix(1700000000, 0)
	for _, p := range []string{"dst/Readme", "a/README", "b/Readme"} {
		os.Chtimes(filepath.Join(d, p), mt, mt)
	}
	asked := 0
	opt := &Options{OnConflict: func(string, bool) (Resolution, bool) {
		asked++
		return Replace, false
	}}
	if err := Copy(bg, []string{filepath.Join(d, "a/README"), filepath.Join(d, "b/Readme")}, filepath.Join(d, "dst"), opt); err != nil {
		t.Fatal(err)
	}
	if asked != 1 {
		t.Errorf("asked %d times, want 1", asked)
	}
	if got := read(t, filepath.Join(d, "dst/Readme")); got != "new!" {
		t.Errorf("Readme=%q; dst holds %v", got, names(t, filepath.Join(d, "dst")))
	}
}

// N3: a file system whose case table goes beyond Unicode simple folding
// (NTFS maps U+0131, dotless i, to I) finds "I" as the "ı" this call wrote;
// the identity is compared with every name written in the folder.
func TestDotlessIFoldStandIn(t *testing.T) {
	fold := func(s string) string { return strings.ReplaceAll(s, "ı", "I") }
	foldLookups(t, true, func(a, b string) bool { return strings.EqualFold(fold(a), fold(b)) })
	d := t.TempDir()
	needExactNames(t, d)
	write(t, filepath.Join(d, "src/P/I"), "upper")
	write(t, filepath.Join(d, "src/P/ı"), "dotless")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	if err := Copy(bg, []string{filepath.Join(d, "src/P")}, filepath.Join(d, "dst"), answer(Replace, true)); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(d, "dst/P/I")); got != "upper" {
		t.Errorf("I=%q; dst/P holds %q", got, names(t, filepath.Join(d, "dst/P")))
	}
	if got := read(t, filepath.Join(d, "dst/P/ı (2)")); got != "dotless" {
		t.Errorf("dotless i (2)=%q; dst/P holds %q", got, names(t, filepath.Join(d, "dst/P")))
	}
}

// N4: non-ASCII case variants meet through the metadata fallback when the
// file system numbers items per name (stable false), which needs foldKey
// to put "Äpfel" and "äpfel" under one key.
func TestNonASCIICaseFoldFallback(t *testing.T) {
	caseFoldLookups(t, false)
	d := t.TempDir()
	needExactNames(t, d)
	write(t, filepath.Join(d, "src/P/Äpfel"), "upper")
	write(t, filepath.Join(d, "src/P/äpfel"), "lower")
	os.Mkdir(filepath.Join(d, "dst"), 0o755)
	if err := Copy(bg, []string{filepath.Join(d, "src/P")}, filepath.Join(d, "dst"), answer(Replace, true)); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(d, "dst/P/Äpfel")); got != "upper" {
		t.Errorf("Äpfel=%q; dst/P holds %q", got, names(t, filepath.Join(d, "dst/P")))
	}
	if got := read(t, filepath.Join(d, "dst/P/äpfel (2)")); got != "lower" {
		t.Errorf("äpfel (2)=%q; dst/P holds %q", got, names(t, filepath.Join(d, "dst/P")))
	}
}
