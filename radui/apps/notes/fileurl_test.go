package main

import "testing"

func TestFileURL(t *testing.T) {
	for _, c := range []struct {
		path    string
		windows bool
		want    string
	}{
		{"/tmp/note.pdf", false, "file:///tmp/note.pdf"},
		{"/home/me/My Notes/a#1%.pdf", false, "file:///home/me/My%20Notes/a%231%25.pdf"},
		{`C:\Users\me\note.pdf`, true, "file:///C:/Users/me/note.pdf"},
		{`c:\My Notes\a#1.pdf`, true, "file:///c:/My%20Notes/a%231.pdf"},
		{`\\server\share\dir\note.pdf`, true, "file://server/share/dir/note.pdf"},
		{`\\server\share\My Notes.pdf`, true, "file://server/share/My%20Notes.pdf"},
	} {
		if got := fileURL(c.path, c.windows); got != c.want {
			t.Errorf("fileURL(%q, %v) = %q, want %q", c.path, c.windows, got, c.want)
		}
	}
}
