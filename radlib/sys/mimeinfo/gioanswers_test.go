package mimeinfo

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// The tests in this file record what gio info (GLib 2.80.0) answered for
// shared-mime-info 2.4, over small copies of the parts of that database
// involved.

// TestTextSniffAsGIO: content no rule matches is text when its first 128
// bytes are, whatever follows: /usr/lib/lsb/init-functions and most Vim
// scripts have escape bytes further on and are text/plain to GIO.
func TestTextSniffAsGIO(t *testing.T) {
	var db DB
	a := strings.Repeat("a", 10)
	b := strings.Repeat("b", 200)
	for in, want := range map[string]string{
		strings.Repeat("a", 128) + "\x1b": textPlain,
		strings.Repeat("a", 127) + "\x1b": octetStream,
		strings.Repeat("a", 128) + "\x00": textPlain,
		a + "\x1b" + b:                    octetStream,
		a + "\t\n\r" + b + "\x00":         textPlain,
		a + "\f" + b + "\x00":             octetStream,
		a + "\b" + b + "\x00":             octetStream,
		a + "\f\b" + b:                    textPlain,
		a + "\x7f\x80" + b + "\x00":       textPlain,
	} {
		if got := db.TypeOf("", []byte(in)); got != want {
			t.Errorf("TypeOf(%d bytes, %q...) = %q, want %q", len(in), in[8:14], got, want)
		}
	}
}

// TestDanglingLink: gio calls a link to nothing, or to itself,
// inode/symlink.
func TestDanglingLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges")
	}
	dir := t.TempDir()
	var db DB
	for name, target := range map[string]string{"gone.png": "nowhere", "loop": "loop"} {
		p := filepath.Join(dir, name)
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
		if got, err := db.TypeOfFile(p); err != nil || got != "inode/symlink" {
			t.Errorf("TypeOfFile(%s) = %q, %v", name, got, err)
		}
	}
	if _, err := db.TypeOfFile(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing file has a type")
	}
}

// TestGlobsAsGIO: how xdgmime combines the kinds of glob.
func TestGlobsAsGIO(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mime")
	mimeinfoWrite(t, dir, map[string]string{
		"globs2": "50:application/gzip:*.gz\n" +
			"50:application/x-trash:*~\n" +
			"50:text/x-fortran:*.f\n" +
			"50:text/x-scons:sconscript.*\n" +
			"50:text/x-makefile:makefile\n" +
			"10:text/x-makefile:makefile.*\n" +
			"50:image/tiff:*.tif\n",
	})
	db := mimeinfoOpen(t, dir)
	for name, want := range map[string]string{
		// A suffix match is found both as written and in lower case,
		// which counts twice: the other patterns are not asked.
		"sconscript.f":   "text/x-fortran",
		"Sconscript.f":   "text/x-fortran",
		"makefile.x.gz":  "application/gzip",
		"makefile~":      "application/x-trash",
		"sconscript.abc": "text/x-scons",
		// Only ASCII letters are lowered.
		"ma\u212aefile": octetStream,
		"x.T\u0130F":    octetStream,
		"x.TIF":         "image/tiff",
		"MAKEFILE":      "text/x-makefile",
	} {
		if got := db.TypeOf(name, nil); got != want {
			t.Errorf("TypeOf(%q) = %q, want %q", name, got, want)
		}
	}
}

// TestGlobsPerFolder: each folder gives its own longest pattern, and the
// higher folder's comes first.
func TestGlobsPerFolder(t *testing.T) {
	user := filepath.Join(t.TempDir(), "mime")
	sys := filepath.Join(t.TempDir(), "mime")
	mimeinfoWrite(t, user, map[string]string{"globs2": "50:application/x-user-txt:*.txt\n"})
	mimeinfoWrite(t, sys, map[string]string{"globs2": "50:text/vnd.kde.kcrash-report:*.kcrash.txt\n50:text/plain:*.txt\n"})
	db := mimeinfoOpen(t, user, sys)
	if got := db.TypeOf("a.kcrash.txt", nil); got != "application/x-user-txt" {
		t.Errorf("TypeOf = %q", got)
	}
	want := []string{"application/x-user-txt", "text/vnd.kde.kcrash-report"}
	if got := db.matchGlobs("a.kcrash.txt"); !slices.Equal(got, want) {
		t.Errorf("matchGlobs = %q, want %q", got, want)
	}
}

// TestMagicTie: of two rules of one priority the first in the file wins,
// whatever the name says.
func TestMagicTie(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mime")
	mimeinfoWrite(t, dir, map[string]string{
		"globs2": "50:a/one:*.x\n50:a/two:*.x\n",
		"magic": string(mimeinfoMagic(
			mimeinfoSection{90, "a/other", []mimeinfoRule{{value: "HDR"}}},
			mimeinfoSection{90, "a/two", []mimeinfoRule{{value: "HDR"}}},
		)),
	})
	if got := mimeinfoOpen(t, dir).TypeOf("f.x", []byte("HDR")); got != "a/other" {
		t.Errorf("TypeOf = %q", got)
	}
}

// TestDatabaseSpellings covers two oddities of shared-mime-info 2.4:
// description files named in lower case, and types listed both as an
// alias and with globs of their own.
func TestDatabaseSpellings(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mime")
	const xlsm = "application/vnd.ms-excel.sheet.macroEnabled.12"
	mimeinfoWrite(t, dir, map[string]string{
		"globs2":        "50:" + xlsm + ":*.xlsm\n50:application/x-x509-ca-cert:*.crt\n",
		"aliases":       "application/x-x509-ca-cert application/pkix-cert\napplication/x-pdf application/pdf\n",
		"generic-icons": "application/x-x509-ca-cert:text-x-generic\n",
		"application/vnd.ms-excel.sheet.macroenabled.12.xml": `<mime-type type="` + xlsm + `"><comment>Excel spreadsheet</comment></mime-type>`,
	})
	db := mimeinfoOpen(t, dir)
	if got := db.Comment(xlsm, ""); got != "Excel spreadsheet" {
		t.Errorf("Comment = %q", got)
	}
	for mime, want := range map[string][]string{
		"application/x-x509-ca-cert": {"application-x-x509-ca-cert", "application-pkix-cert", "text-x-generic"},
		"application/x-pdf":          {"application-pdf", "application-x-generic"},
	} {
		if got := db.IconNames(mime); !slices.Equal(got, want) {
			t.Errorf("IconNames(%q) = %q, want %q", mime, got, want)
		}
	}
}
