package update

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// openSelf opens the running program and checks that the file at its path
// is still the one Windows started: a running program can be renamed, and
// QueryFullProcessImageName then gives the new name.
func openSelf() (*os.File, string, error) {
	name, err := resolvedSelf()
	if err != nil {
		return nil, "", err
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, "", err
	}
	const currentProcess = ^win32.Handle(0)
	image, err := win32.QueryFullProcessImageName(currentProcess, 0)
	if err == nil && !strings.EqualFold(image, name) {
		err = errors.New("the program was replaced since it started")
	}
	if err != nil {
		f.Close()
		return nil, "", err
	}
	return f, name, nil
}

func lockTarget(name string) (unlock func(), err error) { return privilege.LockProgram(name) }

// stage makes the new program's file in a private folder beside target, so
// that nobody else can have it open when it goes into place (see
// internal/privilege).
func stage(target string) (*os.File, error) {
	dir := tempName(target, helperNewTag)
	if err := privilege.MkdirPrivate(dir); err != nil {
		return nil, err
	}
	// A name of its own that users cannot see.
	f, err := privilege.CreatePrivate(filepath.Join(dir, rand.Text()))
	if err != nil {
		os.Remove(dir)
		return nil, err
	}
	return f, nil
}

// unstage removes what stage made. The file may have been moved.
func unstage(name string) {
	os.Remove(name)
	os.Remove(filepath.Dir(name))
}

// removeStaged removes what the stage of a helper that was killed left.
func removeStaged(name string) error { return os.RemoveAll(name) }

func openToOthers(*os.File, fs.FileInfo) error { return nil } // publish does it

// accessList is what publish gives the new program: the old one's.
func accessList(name string) ([]byte, error) { return privilege.AccessList(name) }

func publish(staged string, list []byte) error { return privilege.SetAccessList(staged, list) }

// removeOld removes the program that was moved aside. It still runs, this
// process included, so Windows removes it at the next restart.
func removeOld(name string) { privilege.RemoveNowOrLater(name) }
