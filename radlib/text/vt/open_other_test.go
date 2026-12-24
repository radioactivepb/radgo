//go:build !unix

package vt

import (
	"encoding/base64"
	"strings"
	"testing"
)

// A path in terminal output is refused before the system looks at it: on
// Windows a network path would sign in to the server it names (#291).
func TestFileMediumUntouched(t *testing.T) {
	var got string
	s := NewScreen(80, 24, &Options{FileMedia: true, OnReply: func(b []byte) { got = string(b) }})
	for _, m := range []string{"f", "t", "s"} {
		// A path that was looked at would be reported as missing.
		path := base64.StdEncoding.EncodeToString([]byte(`C:\radgo-no-such-folder\x.png`))
		got = ""
		s.Write([]byte("\x1b_Ga=T,f=100,i=1,t=" + m + ";" + path + "\x1b\\"))
		if !strings.Contains(got, "ENOTSUP:") {
			t.Errorf("t=%s: reply %q, want ENOTSUP", m, got)
		}
	}
}
