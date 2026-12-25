//go:build darwin || windows

package mimeinfo

// What the live tests on macOS and Windows share. Set
// RADLIB_MIMEINFO_LIVE=1 to compare the answers with the system's.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// liveExtensions are the common extensions the live tests compare.
var liveExtensions = strings.Fields(`txt md html htm css js mjs ts json xml csv tsv yaml yml toml ini log
	sh bat ps1 py c h cpp go rs java swift rb php sql
	pdf ps rtf doc docx xls xlsx ppt pptx odt ods odp epub
	png jpg jpeg gif bmp tif tiff webp svg ico heic avif psd
	mp3 m4a wav flac ogg opus aac aiff mid mp4 m4v mov avi mkv webm mpg wmv
	zip gz tar bz2 xz zst 7z rar iso dmg exe dll msi apk jar wasm deb
	ttf otf woff woff2 ics vcf eml plist torrent srt gpx kml
	PNG Txt radlibnone`)

func liveEnabled(t *testing.T) {
	if os.Getenv("RADLIB_MIMEINFO_LIVE") != "1" {
		t.Skip("set RADLIB_MIMEINFO_LIVE=1 to compare with the system's file types")
	}
}

// liveWrite writes one file per extension, "file.<ext>" in a folder of
// its own (names differing only in case need two), and returns the paths.
func liveWrite(t *testing.T) map[string]string {
	dir := t.TempDir()
	out := map[string]string{}
	for _, ext := range liveExtensions {
		d := dir
		if ext != strings.ToLower(ext) {
			d = filepath.Join(dir, "case")
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		p := filepath.Join(d, "file."+ext)
		if err := os.WriteFile(p, []byte("radlib live test\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		out[ext] = p
	}
	return out
}

// liveContents are files with no extension, so only their bytes speak.
// Neither system has content rules here: text or not is the question.
var liveContents = []struct{ name, data, want string }{
	{"ascii", "plain text\nsecond line\n", textPlain},
	{"utf8", "h\u00e9llo w\u00f6rld \u2014 \u65e5\u672c\u8a9e\r\n", textPlain},
	{"latin1", "caf\xe9 cr\xe8me br\xfbl\xe9e\n", textPlain},
	{"script", "#!/bin/sh\necho hello\n", textPlain},
	{"empty", "", zeroSize},
	{"png", "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89", octetStream},
	{"zip", "PK\x03\x04\x14\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00\x00\x00\x00", octetStream},
	{"binary", "\x00\x01\x02\x03\x04\x05\x06\x07\x7f\x80\xfe\xff\x00\x00", octetStream},
}

// liveContentCheck compares TypeOfFile on the content samples and a
// folder, and calls system for each file to log what the system says.
func liveContentCheck(t *testing.T, system func(path string) string) {
	dir := t.TempDir()
	for _, c := range liveContents {
		p := filepath.Join(dir, c.name)
		if err := os.WriteFile(p, []byte(c.data), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := TypeOfFile(p)
		if err != nil {
			t.Error(err)
			continue
		}
		if got != c.want {
			t.Errorf("content %s: TypeOfFile = %q, want %q", c.name, got, c.want)
		}
		t.Logf("content %-7s package %-26s %s", c.name, got, system(p))
	}
	if got, err := TypeOfFile(dir); got != "inode/directory" || err != nil {
		t.Errorf("folder: TypeOfFile = %q, %v", got, err)
	}
}
