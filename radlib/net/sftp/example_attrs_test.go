package sftp_test

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/sftp"
)

// Attrs report the file type in the mode bits.
func ExampleAttrs() {
	dir := sftp.Attrs{Flags: sftp.AttrPermissions, Perm: 0o040755}
	file := sftp.Attrs{Flags: sftp.AttrPermissions | sftp.AttrSize, Perm: 0o100644, Size: 12}
	fmt.Println(dir.IsDir(), dir.IsRegular(), file.IsDir(), file.IsRegular())
	// Output: true false false true
}

// Server refusals are *StatusError values.
func ExampleStatusError() {
	err := error(&sftp.StatusError{Code: sftp.StatusNoSuchFile, Msg: "no such file"})
	var se *sftp.StatusError
	fmt.Println(errors.As(err, &se), se.Code == sftp.StatusNoSuchFile)
	fmt.Println(errors.Is(err, fs.ErrNotExist))
	// Output:
	// true true
	// true
}

// Upload, list and delete over an established client (see Example for how
// to get one from an SSH session).
func ExampleClient_Upload() {
	var s *sftp.Client // from sftp.NewClient
	if s == nil {
		return
	}
	h, err := s.Open("hello.txt", sftp.FlagWrite|sftp.FlagCreate|sftp.FlagTrunc, &sftp.Attrs{Flags: sftp.AttrPermissions, Perm: 0o644})
	if err != nil {
		log.Fatal(err)
	}
	if _, err := s.Upload(h, 0, strings.NewReader("hello\n")); err != nil {
		log.Fatal(err)
	}
	if err := s.CloseHandle(h); err != nil {
		log.Fatal(err)
	}

	d, err := s.OpenDir(".")
	if err != nil {
		log.Fatal(err)
	}
	for {
		entries, err := s.ReadDir(d)
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Fatal(err)
		}
		for _, e := range entries {
			fmt.Println(e.Name, e.Attrs.Size)
		}
	}
	s.CloseHandle(d)
	s.Remove("hello.txt")
}
