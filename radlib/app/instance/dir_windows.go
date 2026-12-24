package instance

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// localAppData returns the user's LocalAppData folder, which it creates
// when missing. A variable for tests.
var localAppData = func() (string, error) {
	return win32.SHGetKnownFolderPath(&win32.FOLDERID_LocalAppData, win32.KF_FLAG_CREATE)
}

// elevated reports whether this copy runs as administrator. A variable
// for tests.
var elevated = privilege.Elevated

// programFiles returns the Program Files folder, where only
// administrators can create anything. A variable for tests.
var programFiles = func() (string, error) {
	return win32.SHGetKnownFolderPath(&folderProgramFiles, 0)
}

// folderProgramFiles is FOLDERID_ProgramFiles; for a 32-bit program on
// 64-bit Windows it is "Program Files (x86)".
var folderProgramFiles = win32.GUID{Data1: 0x905e63b6, Data2: 0xc1bf, Data3: 0x494e, Data4: [8]byte{0xb2, 0x9c, 0x65, 0xb7, 0x32, 0xd3, 0xd2, 0x1a}}

// userDir is the folder for the files when Options.Dir is empty. For a
// normal copy it is radgo\instance in LocalAppData, whose access list
// keeps other users out of what is made in it. The place must stay:
// launches of older and newer builds find each other by it. It is not the
// Temp folder, which TMP may point at a folder all users share, and which
// cleaners empty; nor is there a fallback to it. The LOCALAPPDATA variable
// is not used, as two launches may have different ones.
//
// For an elevated copy it is elevatedDir. A service account that may not
// write there although its token counts as elevated uses the normal
// folder: nobody logs on as such an account to run programs with fewer
// rights.
func userDir() (string, error) {
	if elevated() {
		dir, err := elevatedDir()
		if err == nil {
			return dir, nil
		}
		const errorInvalidOwner = syscall.Errno(1307)
		refused := errors.Is(err, fs.ErrPermission) || errors.Is(err, errorInvalidOwner)
		if sid, sidErr := userSID(); !refused || sidErr != nil || !serviceAccount(sid) {
			return "", err
		}
	}
	local, err := localAppData()
	if err != nil {
		return "", fmt.Errorf("LocalAppData folder: %w", err)
	}
	return dirs.Ensure(filepath.Join(local, "radgo", "instance"))
}

// elevatedSDDL lets Administrators and SYSTEM, and nobody else, open the
// folder and what is made in it, and takes nothing from the folder above.
// The entry for OWNER RIGHTS keeps a file's owner from changing its
// access list just by being the owner.
const elevatedSDDL = "O:BAD:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)(A;OICI;RC;;;OW)"

// elevatedDir is radgo-elevated-<hash of the user's SID> in Program
// Files, one per user. It is not in the user's own folders, where a
// program without administrator rights could plant a link for an
// elevated one to write through, or connect to the socket. Program Files
// lets only administrators create files, so whatever is there already
// was made by one. The folder is directly in it, not in a shared radgo
// folder: a folder made there gets full rights for its creator's own
// account where that account, not Administrators, becomes the owner, and
// a program of that account without administrator rights has them too.
func elevatedDir() (string, error) {
	root, err := programFiles()
	if err != nil {
		return "", fmt.Errorf("Program Files folder: %w", err)
	}
	sid, err := userSID()
	if err != nil {
		return "", fmt.Errorf("user's SID: %w", err)
	}
	sum := sha256.Sum256([]byte(sid))
	dir := filepath.Join(root, "radgo-elevated-"+hex.EncodeToString(sum[:8]))
	sd, err := win32.SecurityDescriptorFromString(elevatedSDDL)
	if err != nil {
		return "", err
	}
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return "", err
	}
	sa := syscall.SecurityAttributes{SecurityDescriptor: uintptr(unsafe.Pointer(&sd[0]))}
	sa.Length = uint32(unsafe.Sizeof(sa))
	err = syscall.CreateDirectory(p, &sa)
	runtime.KeepAlive(sd)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return "", &os.PathError{Op: "mkdir", Path: dir, Err: err}
	}
	return dir, nil
}

func userSID() (string, error) {
	t, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return "", err
	}
	defer t.Close()
	u, err := t.GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String()
}

// serviceAccount reports whether sid is Local Service, Network Service, a
// service's own account or an IIS application pool's.
func serviceAccount(sid string) bool {
	return sid == "S-1-5-19" || sid == "S-1-5-20" ||
		strings.HasPrefix(sid, "S-1-5-80-") || strings.HasPrefix(sid, "S-1-5-82-")
}
