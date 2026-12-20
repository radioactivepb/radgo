package mimeinfo

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestGIO compares TypeOfFile, Comment and IconNames with GIO's answers
// (gio info) over the installed shared-mime-info database, for sample
// files in a temporary folder. GIO reads mime.cache, so this also checks
// that the text files say the same. Run it with
//
//	RADLIB_MIMEINFO_GIO=1 go test -run TestGIO ./sys/mimeinfo
//
// on a Linux system with gio (libglib2.0-bin) and shared-mime-info in
// /usr/share/mime.
func TestGIO(t *testing.T) {
	if os.Getenv("RADLIB_MIMEINFO_GIO") == "" {
		t.Skip("set RADLIB_MIMEINFO_GIO=1 to compare with gio over /usr/share/mime")
	}
	gio, err := exec.LookPath("gio")
	if err != nil {
		t.Skip("no gio")
	}
	db, err := Open([]string{"/usr/share/mime"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	dir := t.TempDir()
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	elf := "\x7fELF\x02\x01\x01\x00" + strings.Repeat("\x00", 8) + "\x02\x00\x3e\x00"
	files := map[string]string{
		"main.go":         "package main\n",
		"noext-latin1":    "caf\xe9 au lait\n", // #551: GIO counts bytes >= 0x80 as text
		"X.SDP":           "caf\xe9 au lait\n",
		"latin1.spx":      "caf\xe9 au lait\n",
		"noext-sjis":      "\x93\xfa\x96\x7b\x8c\xea\n",
		"noext-vt":        "hello\vworld\n", // #572: GLib's g_ascii_isspace has no \v
		"noext-del":       "hi\x7f there\n", // #572: GIO takes 0x7f as text
		"a.c":             "int x;\n",
		"a.C":             "int x;\n",
		"a.h":             "int x;\n",
		"a.py":            "print(1)\n",
		"script":          "#!/bin/sh\necho hi\n",
		"pyscript":        "#!/usr/bin/env python3\nprint(1)\n",
		"Makefile":        "all:\n",
		"README":          "read me\n",
		"notes.txt":       "hello\n",
		"notes.md":        "# hi\n",
		"x.json":          "{}\n",
		"x.xml":           "<?xml version=\"1.0\"?><a/>\n",
		"noext-xml":       "<?xml version=\"1.0\"?><a/>\n",
		"x.html":          "<!DOCTYPE html><html></html>\n",
		"noext-html":      "<!DOCTYPE html><html></html>\n",
		"x.svg":           "<svg xmlns=\"http://www.w3.org/2000/svg\"/>\n",
		"image.png":       png,
		"noext-png":       png,
		"wrong.txt":       png,
		"x.pdf":           "%PDF-1.7\n",
		"noext-pdf":       "%PDF-1.7\n",
		"x.zip":           "PK\x03\x04" + strings.Repeat("\x00", 26),
		"x.tar.gz":        "\x1f\x8b\x08\x00",
		"x.gz":            "\x1f\x8b\x08\x00",
		"noext-gz":        "\x1f\x8b\x08\x00",
		"x.doc":           "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1" + strings.Repeat("\x00", 24),
		"text.doc":        "just text\n",
		"prog":            elf,
		"blob":            "\x00\x01\x02\x03\x04",
		"empty":           "",
		"empty.txt":       "",
		"x.desktop":       "[Desktop Entry]\n",
		"x.mp3":           "ID3\x03\x00",
		"x.ogg":           "OggS\x00\x02",
		"x.jpg":           "\xff\xd8\xff\xe0\x00\x10JFIF\x00",
		"x.unknownext":    "hello there\n",
		"x.unknownbinext": "\x00\x00\x00",
		"x.sh":            "echo\n",
		"x.rs":            "fn main(){}\n",
		"x.ts":            "let x = 1\n",
		"CMakeLists.txt":  "project(x)\n",
		"todo.txt":        "x\n",
		"libx.so.1":       elf,
		"123.vdr":         "\x00\x00\x01\xba",
		"x.1":             ".TH X 1\n",
		"README.md":       "# r\n",
		"Readme.txt":      "r\n",
		"meson.build":     "project('x')\n",
		"core":            elf,
		"X.TAR.GZ":        "\x1f\x8b\x08\x00",
		"x.anim5":         "\x00",
		"perf.data":       "PERFILE2",
		"x.so.x":          elf,
		// Several globs, no magic: the text/binary sniff picks.
		"x.pot":         "msgid \"\"\n",
		"x.dot":         "digraph { a -> b }\n",
		"x.mo":          "model M end M;\n",
		"bin.mo":        "\xde\x12\x04\x95\x00\x00\x00\x00",
		"x.dts":         "/dts-v1/;\n",
		"noext-desktop": "[Desktop Entry]\nExec=true\n",
		"x.spx":         "<?xml version=\"1.0\"?><plist/>\n",
		"x.xlsm":        "PK\x03\x04" + strings.Repeat("\x00", 26),
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	env := append(os.Environ(), "LANG=C", "LC_ALL=C", "XDG_DATA_DIRS=/usr/share", "XDG_DATA_HOME="+filepath.Join(dir, "nohome"))
	for name := range files {
		p := filepath.Join(dir, name)
		cmd := exec.Command(gio, "info", "-a", "standard::content-type,standard::description,standard::icon", p)
		cmd.Env = env
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("gio info %s: %v", name, err)
		}
		attr := map[string]string{}
		for _, line := range strings.Split(string(out), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), ": ")
			if ok {
				attr[k] = v
			}
		}
		want := attr["standard::content-type"]
		got, err := db.TypeOfFile(p)
		if err != nil || got != want {
			t.Errorf("%s: TypeOfFile = %q, %v; gio %q", name, got, err, want)
			continue
		}
		if d := attr["standard::description"]; d != "" && d != db.Comment(got, "") {
			t.Errorf("%s: Comment(%q) = %q; gio %q", name, got, db.Comment(got, ""), d)
		}
		// gio lists the themed icon names; ours must come in the same
		// order (gio adds symbolic variants and parent names after).
		icons := strings.Split(strings.TrimPrefix(attr["standard::icon"], ""), ", ")
		ours := db.IconNames(got)
		j := 0
		for _, ic := range icons {
			if j < len(ours) && ic == ours[j] {
				j++
			}
		}
		if j < len(ours) {
			t.Errorf("%s: IconNames(%q) = %q; gio %q", name, got, ours, icons)
		}
	}
}
