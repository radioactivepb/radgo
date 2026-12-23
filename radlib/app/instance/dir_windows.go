package instance

import (
	"fmt"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// localAppData returns the user's LocalAppData folder, which it creates
// when missing. A variable for tests.
var localAppData = func() (string, error) {
	return win32.SHGetKnownFolderPath(&win32.FOLDERID_LocalAppData, win32.KF_FLAG_CREATE)
}

// userDir is the folder for the files when Options.Dir is empty:
// radgo\instance in LocalAppData, whose access list keeps other users out
// of what is made in it. The place must stay: launches of older and newer
// builds find each other by it. It is not the Temp folder, which TMP may
// point at a folder all users share, and which cleaners empty; nor is
// there a fallback to it. The LOCALAPPDATA variable is not used, as two
// launches may have different ones.
func userDir() (string, error) {
	local, err := localAppData()
	if err != nil {
		return "", fmt.Errorf("LocalAppData folder: %w", err)
	}
	return dirs.Ensure(filepath.Join(local, "radgo", "instance"))
}
