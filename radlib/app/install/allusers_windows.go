package install

import (
	"errors"
	"syscall"

	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
	"git.radon.win/radon/radgo/radlib/sys/elevate"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

func init() {
	const hive = win32.HKEY_LOCAL_MACHINE
	allUsersSys = &allUsersHost{
		elevated: elevate.IsElevated,
		folders: func() (programFiles, startMenu string, err error) {
			if programFiles, err = win32.SHGetKnownFolderPath(&win32.FOLDERID_ProgramFiles, win32.KF_FLAG_DONT_VERIFY); err != nil {
				return "", "", err
			}
			startMenu, err = win32.SHGetKnownFolderPath(&win32.FOLDERID_CommonPrograms, win32.KF_FLAG_DONT_VERIFY)
			return programFiles, startMenu, err
		},
		checkFolder:   elevate.CheckFolder,
		checkMenu:     func(dir string) error { return privilege.CheckMenuFolder(dir) },
		lock:          privilege.LockProgram,
		lockName:      privilege.LockName,
		mkdirPrivate:  privilege.MkdirPrivate,
		accessList:    privilege.AccessList,
		setAccessList: privilege.SetAccessList,
		removeLater:   privilege.RemoveNowOrLater,
		shortcut:      shellLink,
		register:      assoc.RegisterAllUsers,
		unregister:    assoc.UnregisterAllUsers,
		location: func(key string) (string, bool) {
			// The name first: some installers write no location.
			_, err := win32.RegString(hive, key, "DisplayName")
			dir, derr := win32.RegString(hive, key, "InstallLocation")
			return dir, err == nil || derr == nil
		},
		setValues: func(key string, vals []regValue, empty []string) error {
			for _, v := range vals {
				var err error
				if v.isDW {
					err = win32.RegSetDWORD(hive, key, v.name, v.dword)
				} else {
					err = win32.RegSetString(hive, key, v.name, v.str)
				}
				if err != nil {
					return err
				}
			}
			for _, name := range empty {
				if err := win32.RegDeleteValue(hive, key, name); err != nil && !errors.Is(err, syscall.Errno(win32.ERROR_FILE_NOT_FOUND)) {
					return err
				}
			}
			return nil
		},
		deleteKey: func(key string) error { return win32.RegDeleteKeyNoLink(hive, key, uninstallValueNames) },
		changed:   func() { win32.SHChangeNotify(win32.SHCNE_ASSOCCHANGED, win32.SHCNF_IDLIST, 0, 0) },
	}
}
