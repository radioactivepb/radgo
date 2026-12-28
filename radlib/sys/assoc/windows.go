//go:build windows

package assoc

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"os"
	"os/user"
	"strings"
	"syscall"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

const (
	winUserChoiceURL = `Software\Microsoft\Windows\Shell\Associations\UrlAssociations\%s\UserChoice`
	winUserChoiceExt = `Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\%s\UserChoice`
)

// Register registers the program for the types, for the current
// user only (HKEY_CURRENT_USER\Software\Classes; no administrator rights
// needed). A URL scheme gets a key of its own with "URL Protocol" and an
// open command; a file type gets a ProgID named <App.ID><extension>
// ("org.example.App.ex") that each of its extensions lists under
// OpenWithProgids and names as its default. Windows takes the extensions
// from the "*.ext" Patterns, or, when there are none, from the MIME
// type's known extensions; a type with neither is refused. Microsoft
// advises ProgIDs of at most 39 characters; this is not enforced, so keep
// App.ID short enough for its longest first extension. Registering again
// with a different first extension moves the extensions to the new
// ProgID and removes the old one.
//
// A scheme that names a Windows shell class is refused with an error
// saying so: file, folder, directory, drive, http, https, mailto,
// ms-settings, shell, unknown, applications, clsid, interface, typelib,
// appid, mime, network, printers, allfilesystemobjects,
// systemfileassociations, and any name ending in "file" (exefile,
// lnkfile, txtfile and the other shell ProgIDs). A browser registers
// http and https through Default Programs, not as a URL scheme key.
//
// The command is App.Exec (default: this executable) followed by the URL
// or path in quotes ("%1"). An argument holding "%" is refused, as the
// shell would read it as a placeholder. Windows does not escape the URL,
// so one that its sender did not percent-encode, with a quote in it, can
// arrive as several arguments: see App.Exec.
//
// Windows does not let a program make itself the default: the user's
// choice (UserChoice) wins over what Register writes. Check with
// IsDefault and send the user to ShowDefaultAppsSettings when it is
// false. ctx is checked before each registry change.
func Register(ctx context.Context, app App, t Types) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("assoc: %w", err)
	}
	if err := checkID(app.ID); err != nil {
		return err
	}
	exec, err := app.exec()
	if err != nil {
		return err
	}
	ops, _, err := winRegisterPlan(app, exec, t, mime.ExtensionsByType, winReadManifest(win32.HKEY_CURRENT_USER, app.ID))
	if err != nil {
		return err
	}
	return winRun(ctx, win32.HKEY_CURRENT_USER, ops)
}

// RegisterAllUsers is Register for every user of the computer
// (HKEY_LOCAL_MACHINE\Software\Classes). It needs administrator rights,
// and App.Exec must name a program that only an administrator can change:
// every user's shell will start it. Set App.Exec, never leave it to the
// running executable. Each file type needs a "*.ext" pattern
// (CheckAllUsers).
//
// What is there of other programs stays: a URL scheme that another program
// registered for all users is left out, and an extension that has a default
// or a Content Type keeps it. The program is then one that "Open with"
// offers. What a user registered or chose for themselves wins over all of
// it. UnregisterAllUsers removes it.
//
// Experimental: new in 1.3.
func RegisterAllUsers(ctx context.Context, app App, t Types) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("assoc: %w", err)
	}
	if err := checkID(app.ID); err != nil {
		return err
	}
	if len(app.Exec) == 0 {
		return errors.New("assoc: RegisterAllUsers needs App.Exec")
	}
	there := func(key, name string) string {
		v, _ := win32.RegString(win32.HKEY_LOCAL_MACHINE, winClasses+key, name)
		return v
	}
	ops, _, err := winRegisterPlanFor(app, app.Exec, t, winPatternsOnly, winReadManifest(win32.HKEY_LOCAL_MACHINE, app.ID), there)
	if err != nil {
		return err
	}
	return winRun(ctx, win32.HKEY_LOCAL_MACHINE, ops)
}

// UnregisterAllUsers removes what RegisterAllUsers wrote, by the rules of
// Unregister. It needs administrator rights.
//
// Experimental: new in 1.3.
func UnregisterAllUsers(ctx context.Context, app App) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("assoc: %w", err)
	}
	if err := checkID(app.ID); err != nil {
		return err
	}
	return winRun(ctx, win32.HKEY_LOCAL_MACHINE, winUnregisterPlan(app, winReadManifest(win32.HKEY_LOCAL_MACHINE, app.ID)))
}

// Unregister removes what Register wrote for the app: its
// ProgIDs, the OpenWithProgids entries, extension defaults that still
// name its ProgIDs, and URL scheme keys it still owns. An extension's
// key goes too when nothing else is left in it. Only keys of the forms Register writes are removed,
// whatever its record in the registry says. ctx is checked before each registry change.
func Unregister(ctx context.Context, app App) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("assoc: %w", err)
	}
	if err := checkID(app.ID); err != nil {
		return err
	}
	return winRun(ctx, win32.HKEY_CURRENT_USER, winUnregisterPlan(app, winReadManifest(win32.HKEY_CURRENT_USER, app.ID)))
}

func winReadManifest(hive win32.HKEY, id string) winManifest {
	s, _ := win32.RegString(hive, winManifestKey+id, "Schemes")
	f, _ := win32.RegString(hive, winManifestKey+id, "Files")
	return parseWinManifest(s, f)
}

func winNotFound(err error) bool {
	var e syscall.Errno
	return errors.As(err, &e) && e == win32.ERROR_FILE_NOT_FOUND
}

// winRun applies the changes, then tells the shell the associations
// changed.
func winRun(ctx context.Context, hive win32.HKEY, ops []winOp) error {
	changed := false
	defer func() {
		if changed {
			win32.SHChangeNotify(win32.SHCNE_ASSOCCHANGED, win32.SHCNF_IDLIST, 0, 0)
		}
	}()
	for _, op := range ops {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("assoc: %w", err)
		}
		if op.guarded {
			if v, err := win32.RegString(hive, op.key, op.name); err != nil || v != op.data {
				continue
			}
		}
		var err error
		switch op.kind {
		case winSet:
			err = win32.RegSetString(hive, op.key, op.name, op.data)
		case winDelValue:
			err = win32.RegDeleteValue(hive, op.key, op.name)
		case winDelTree:
			err = win32.RegDeleteTree(hive, op.key)
		case winDelEmpty:
			if winDeleteEmptyKey(hive, op.key) != nil {
				continue // in use (a subkey), or gone: an empty key does no harm
			}
		}
		if op.kind != winSet && winNotFound(err) {
			continue
		}
		if err != nil {
			root := "HKCU"
			if hive == win32.HKEY_LOCAL_MACHINE {
				root = "HKLM"
			}
			return fmt.Errorf(`assoc: registry %s\%s: %w`, root, op.key, err)
		}
		changed = true
	}
	return nil
}

// winDeleteEmptyKey deletes a key under winClasses that holds no value
// and no subkey; a key with a value stays without an error. HKCU's
// Software\Classes is itself a registry link, to HKEY_USERS\<SID>_Classes,
// so the key is opened there: RegDeleteKeyNoLink follows no link.
func winDeleteEmptyKey(hive win32.HKEY, key string) error {
	const hkeyUsers win32.HKEY = 0x80000003
	sub, ok := strings.CutPrefix(key, winClasses)
	if !ok || sub == "" {
		return syscall.EINVAL
	}
	if hive != win32.HKEY_CURRENT_USER {
		return win32.RegDeleteKeyNoLink(hive, key, nil)
	}
	u, err := user.Current()
	if err != nil {
		return err
	}
	return win32.RegDeleteKeyNoLink(hkeyUsers, u.Uid+`_Classes\`+sub, nil)
}

// winSchemeDefault returns the ProgID that handles a URL scheme: the
// user's choice, else the scheme's own key when it is a URL protocol.
func winSchemeDefault(s string) string {
	if p, err := win32.RegString(win32.HKEY_CURRENT_USER, fmt.Sprintf(winUserChoiceURL, s), "ProgId"); err == nil && p != "" {
		return p
	}
	if _, err := win32.RegString(win32.HKEY_CLASSES_ROOT, s, "URL Protocol"); err == nil {
		return s
	}
	return ""
}

// winSchemeOwner is the App.ID that Register or RegisterAllUsers wrote into
// the scheme's key, the one the shell uses: a user's own wins over all
// users'. HKEY_CLASSES_ROOT shows the values of both as one key, so the
// user's is looked at by itself first.
func winSchemeOwner(s string) string {
	hive := win32.HKEY_LOCAL_MACHINE
	for _, v := range [][2]string{{"", "URL Protocol"}, {`\shell\open\command`, ""}} {
		if _, err := win32.RegString(win32.HKEY_CURRENT_USER, winClasses+s+v[0], v[1]); err == nil {
			hive = win32.HKEY_CURRENT_USER
		}
	}
	owner, _ := win32.RegString(hive, winClasses+s, winOwner)
	return owner
}

// winExtDefault returns the ProgID that opens an extension: the user's
// choice, else the extension's default value.
func winExtDefault(ext string) string {
	if p, err := win32.RegString(win32.HKEY_CURRENT_USER, fmt.Sprintf(winUserChoiceExt, ext), "ProgId"); err == nil && p != "" {
		return p
	}
	p, _ := win32.RegString(win32.HKEY_CLASSES_ROOT, ext, "")
	return p
}

// Default returns the ProgID of the default handler for a MIME type or
// "x-scheme-handler/<scheme>", or "" with a nil error if there is none.
// The user's choice (UserChoice) comes first, then the class registered
// for the first of the type's extensions that has one. For a scheme
// registered as a URL protocol of its own, the ProgID is the scheme.
func Default(m string) (string, error) {
	if s, ok := strings.CutPrefix(m, "x-scheme-handler/"); ok {
		if checkScheme(s) != nil {
			return "", nil
		}
		return winSchemeDefault(strings.ToLower(s)), nil
	}
	exts, err := mime.ExtensionsByType(m)
	if err != nil {
		return "", nil
	}
	for _, e := range exts {
		if winExt("*"+e) == "" {
			continue
		}
		if p := winExtDefault(strings.ToLower(e)); p != "" {
			return p, nil
		}
	}
	return "", nil
}

// IsDefault reports whether app handles every type: each scheme's key
// is the one Register wrote for app and no choice of the user
// overrides it, and each file extension opens with app's ProgID.
func IsDefault(app App, t Types) (bool, error) {
	if err := checkID(app.ID); err != nil {
		return false, err
	}
	for _, s := range t.Schemes {
		if err := checkScheme(s); err != nil {
			return false, err
		}
		s = strings.ToLower(s)
		if !strings.EqualFold(winSchemeDefault(s), s) {
			return false, nil
		}
		if winSchemeOwner(s) != app.ID {
			return false, nil
		}
	}
	for _, f := range t.Files {
		exts, _, err := winExts(f, mime.ExtensionsByType)
		if err != nil {
			return false, err
		}
		pid := winProgID(app, exts)
		for _, e := range exts {
			if !strings.EqualFold(winExtDefault(e), pid) {
				return false, nil
			}
		}
	}
	return true, nil
}

// ShowDefaultAppsSettings opens the "Default apps" page of Windows
// Settings, where the user can make the program the default handler
// (Windows lets only the user do that).
func ShowDefaultAppsSettings(ctx context.Context) error {
	return Open(ctx, "ms-settings:defaultapps")
}

// Open opens a URL or file with its default handler, through the shell's
// "open" verb (ShellExecute), as Explorer does on a double click. It
// returns once the shell has started the handler.
//
// Open does not judge the target: a program or script is run, and any URL
// scheme reaches its handler. Check a target that comes from a document,
// a message or another program first, and open only the schemes you expect
// (http, https and mailto for a link).
//
// In a URL, a quote, a space and a backslash at the end are
// percent-encoded, so that the handler gets it as one argument. A target
// with a control character, and a path with a quote, are refused. So is a
// file without an extension (or with a space in it) that has a program of
// the same name beside it, "report" and "report.exe", as the shell would
// start the program.
func Open(ctx context.Context, target string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	target, err := winOpenTarget(target)
	if err != nil {
		return err
	}
	target, err = winCheckSibling(target, func(p string) (exists, dir bool) {
		fi, err := os.Stat(p)
		return err == nil, err == nil && fi.IsDir()
	})
	if err != nil {
		return err
	}
	if err := win32.ShellExecute(0, "open", target, "", "", win32.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("assoc: open %s: %w", target, err)
	}
	return nil
}
