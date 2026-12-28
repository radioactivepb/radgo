package assoc

// The Windows registration as a list of registry changes, kept free of
// registry calls so that it is tested on every system (windows.go runs
// the list).

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// winClasses is the per-user class root (HKEY_CURRENT_USER).
const winClasses = `Software\Classes\`

// winManifestKey records what Register wrote for an app, so that
// Unregister can remove it (HKEY_CURRENT_USER).
const winManifestKey = `Software\radlib\assoc\`

// winOwner names the value that marks a URL scheme key as written for
// an App.ID.
const winOwner = "RadlibAssocApp"

type winOpKind int

const (
	winSet      winOpKind = iota // set value name of key to data
	winDelValue                  // delete value name of key
	winDelTree                   // delete key and everything under it
	winDelEmpty                  // delete key if it holds no value and no subkey
)

// winOp is one change under HKEY_CURRENT_USER. A value name of "" is the
// key's default value. A guarded delete runs only when value name of key
// holds data (winDelTree checks name and data the same way).
type winOp struct {
	kind    winOpKind
	key     string
	name    string
	data    string
	guarded bool
}

// winFile is a registered extension: its ProgID, and the MIME type set
// as its Content Type ("" when Register left that alone).
type winFile struct {
	ext, progID, mime string
}

// winManifest is what Register wrote for an app.
type winManifest struct {
	schemes []string
	files   []winFile
}

func (m winManifest) schemesValue() string { return strings.Join(m.schemes, ";") }

func (m winManifest) filesValue() string {
	var parts []string
	for _, f := range m.files {
		parts = append(parts, f.ext+"="+f.progID+"="+f.mime)
	}
	return strings.Join(parts, ";")
}

// parseWinManifest reads the two manifest values. App IDs, extensions
// and MIME types cannot hold ";" or "=" (checkID, winExt, checkMIME).
func parseWinManifest(schemes, files string) winManifest {
	var m winManifest
	for _, s := range strings.Split(schemes, ";") {
		if s != "" {
			m.schemes = append(m.schemes, s)
		}
	}
	for _, e := range strings.Split(files, ";") {
		p := strings.SplitN(e, "=", 3)
		if len(p) == 3 && p[0] != "" && p[1] != "" {
			m.files = append(m.files, winFile{p[0], p[1], p[2]})
		}
	}
	return m
}

// winShellClasses are keys of HKEY_CLASSES_ROOT that the shell itself
// uses; a URL scheme of the same name would replace or break them.
var winShellClasses = []string{
	"file", "folder", "directory", "drive", "exefile", "lnkfile", "batfile", "cmdfile", "comfile",
	"http", "https", "mailto", "ms-settings", "shell", "unknown", "applications", "clsid", "interface",
	"typelib", "appid", "mime", "network", "printers", "allfilesystemobjects", "systemfileassociations",
}

// winCheckScheme refuses a scheme that names a shell class: one of
// winShellClasses or any name ending in "file" (the shell's own ProgIDs,
// such as "txtfile"). s is lower case.
func winCheckScheme(s string) error {
	if slices.Contains(winShellClasses, s) || strings.HasSuffix(s, "file") {
		return fmt.Errorf("assoc: URL scheme %q is a Windows shell class and cannot be registered", s)
	}
	return nil
}

// winOwnProgID reports whether pid is a ProgID Register makes for
// app (<App.ID>.<ext>, one key): what a manifest names is deleted only
// then, so an edited manifest cannot reach other keys. The part after
// App.ID holds no ".", as no extension winExt accepts does, so the
// ProgIDs of an app whose ID extends this one ("<App.ID>.Sub.<ext>")
// are not this app's.
func winOwnProgID(app App, pid string) bool {
	rest, ok := strings.CutPrefix(pid, app.ID+".")
	return ok && rest != "" && !strings.Contains(rest, ".") && !strings.ContainsAny(pid, `\/`)
}

// winExt returns the extension a glob pattern names (".ex" for "*.ex"),
// lower case, or "" when Windows cannot associate the pattern: anything
// but "*." and one plain extension.
func winExt(pattern string) string {
	e, ok := strings.CutPrefix(pattern, "*.")
	if !ok || e == "" {
		return ""
	}
	for i := 0; i < len(e); i++ {
		c := e[i] | 0x20
		if !('a' <= c && c <= 'z' || '0' <= e[i] && e[i] <= '9' || e[i] == '-' || e[i] == '_' || e[i] == '+' || e[i] == '~') {
			return ""
		}
	}
	return "." + strings.ToLower(e)
}

// winExts returns the extensions of a file type: those its Patterns
// name, or, when they name none, the ones byType (mime.ExtensionsByType)
// knows for its MIME type. fromPatterns reports the first case, in which
// the type is ours to define.
func winExts(f FileType, byType func(string) ([]string, error)) (exts []string, fromPatterns bool, err error) {
	for _, p := range f.Patterns {
		if e := winExt(p); e != "" && !slices.Contains(exts, e) {
			exts = append(exts, e)
		}
	}
	if len(exts) > 0 {
		return exts, true, nil
	}
	known, err := byType(f.MIME)
	if err != nil {
		return nil, false, err
	}
	for _, k := range known {
		if e := winExt("*" + k); e != "" && !slices.Contains(exts, e) {
			exts = append(exts, e)
		}
	}
	if len(exts) == 0 {
		return nil, false, fmt.Errorf("assoc: no file extension for %s on Windows (add a \"*.ext\" pattern)", f.MIME)
	}
	return exts, false, nil
}

// winProgID is the ProgID of a file type: the App.ID and its first
// extension ("org.example.App.ex").
func winProgID(app App, exts []string) string { return app.ID + exts[0] }

// winQuote quotes a command-line argument the way CommandLineToArgvW
// reads it back: backslashes are doubled before a quote and at the end.
func winQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			// The backslashes already written become 2n, plus one for
			// the quote.
			b.WriteString(strings.Repeat(`\`, slashes+1))
		}
		if c == '\\' {
			slashes++
		} else {
			slashes = 0
		}
		b.WriteByte(c)
	}
	b.WriteString(strings.Repeat(`\`, slashes))
	b.WriteByte('"')
	return b.String()
}

// winCommand is the shell\open\command line: each argument quoted, then
// "%1" for the URL or file. The shell replaces %-sequences in the line,
// so an argument holding "%" is refused.
func winCommand(cmd []string) (string, error) {
	if len(cmd) == 0 || cmd[0] == "" {
		return "", errors.New("assoc: empty command")
	}
	var parts []string
	for _, a := range cmd {
		if strings.ContainsAny(a, "%\x00") {
			return "", fmt.Errorf("assoc: command argument %q holds %% or NUL", a)
		}
		parts = append(parts, winQuote(a))
	}
	return strings.Join(append(parts, `"%1"`), " "), nil
}

// winIcon is a DefaultIcon value: the first absolute .ico path among
// icons, else the program's first icon resource.
func winIcon(exe string, icons ...string) string {
	for _, i := range icons {
		if strings.EqualFold(filepath.Ext(i), ".ico") && (filepath.IsAbs(i) || strings.HasPrefix(i, `\\`) || len(i) > 2 && i[1] == ':') {
			return i
		}
	}
	return exe + ",0"
}

// CheckWindows reports what Register would refuse in t on Windows,
// on any system: for a build that makes a Windows package. Whether
// Windows knows an extension for a file type without Patterns cannot be
// told elsewhere, so that is not reported.
func CheckWindows(t Types) error {
	known := func(string) ([]string, error) { return []string{".x"}, nil }
	_, _, err := winRegisterPlan(App{ID: "a.b"}, []string{`C:\a.exe`}, t, known, winManifest{})
	return err
}

// CheckAllUsers is CheckWindows for RegisterAllUsers: each file type must
// also have a "*.ext" pattern.
//
// Experimental: new in 1.3.
func CheckAllUsers(t Types) error {
	_, _, err := winRegisterPlan(App{ID: "a.b"}, []string{`C:\a.exe`}, t, winPatternsOnly, winManifest{})
	return err
}

// winPatternsOnly stands in for mime.ExtensionsByType where a file type has
// to name its extensions itself: Go fills that table from HKEY_CLASSES_ROOT,
// so from what any program of the user wrote, and it must not decide what is
// registered for everybody.
func winPatternsOnly(m string) ([]string, error) {
	return nil, fmt.Errorf("assoc: the file type %s needs a \"*.ext\" pattern to be registered for all users", m)
}

// winRegisterPlan returns the registry changes that register t for app,
// with cmd as the command, and the manifest to record, merged with prev
// (what an earlier Register wrote).
//
// The plan first removes what the new manifest no longer covers (an
// extension whose ProgID changed: the old OpenWithProgids entry, and the
// old ProgID when no extension names it any more), then writes the
// manifest, then the keys. A registration that stops part way leaves
// nothing that no manifest records, so Unregister can remove it.
//
// A URL scheme gets HKCU\Software\Classes\<scheme> with "URL Protocol",
// DefaultIcon and shell\open\command. A file type gets a ProgID
// (<App.ID><first extension>) with the same subkeys, and each extension
// lists it under OpenWithProgids and names it as its default; an
// extension from Patterns also gets the MIME type as Content Type.
func winRegisterPlan(app App, cmd []string, t Types, byType func(string) ([]string, error), prev winManifest) ([]winOp, winManifest, error) {
	return winRegisterPlanFor(app, cmd, t, byType, prev, nil)
}

// winLookup returns a value under winClasses, "" when there is none.
type winLookup func(key, name string) string

// winRegisterPlanFor is winRegisterPlan. With there, the plan is for all
// users (HKEY_LOCAL_MACHINE), where no user's own keys lie over what other
// programs and Windows wrote: it leaves alone a scheme of another program,
// and an extension's default and Content Type that are not the app's.
func winRegisterPlanFor(app App, cmd []string, t Types, byType func(string) ([]string, error), prev winManifest, there winLookup) ([]winOp, winManifest, error) {
	if err := checkID(app.ID); err != nil {
		return nil, prev, err
	}
	command, err := winCommand(cmd)
	if err != nil {
		return nil, prev, err
	}
	name := app.Name
	if name == "" {
		name = app.ID
	}
	m := winManifest{schemes: slices.Clone(prev.schemes), files: slices.Clone(prev.files)}
	var ops, stale []winOp
	var oldPIDs []string
	set := func(key, value, data string) {
		ops = append(ops, winOp{kind: winSet, key: winClasses + key, name: value, data: data})
	}
	handler := func(key, icon string) {
		set(key+`\DefaultIcon`, "", icon)
		set(key+`\shell\open\command`, "", command)
	}
	for _, s := range t.Schemes {
		if err := checkScheme(s); err != nil {
			return nil, prev, err
		}
		s = strings.ToLower(s)
		if err := winCheckScheme(s); err != nil {
			return nil, prev, err
		}
		if there != nil && there(s, winOwner) != app.ID && (there(s, "") != "" || there(s+`\shell\open\command`, "") != "") {
			continue
		}
		set(s, "", "URL:"+name)
		set(s, "URL Protocol", "")
		set(s, winOwner, app.ID)
		handler(s, winIcon(cmd[0], app.Icon))
		if !slices.Contains(m.schemes, s) {
			m.schemes = append(m.schemes, s)
		}
	}
	for _, f := range t.Files {
		if f.MIME == "" {
			return nil, prev, errors.New("assoc: FileType without MIME")
		}
		if err := checkMIME(f.MIME); err != nil {
			return nil, prev, err
		}
		exts, defined, err := winExts(f, byType)
		if err != nil {
			return nil, prev, err
		}
		pid := winProgID(app, exts)
		desc := f.Description
		if desc == "" {
			desc = f.MIME
		}
		set(pid, "", desc)
		handler(pid, winIcon(cmd[0], f.Icon, app.Icon))
		for _, e := range exts {
			set(e+`\OpenWithProgids`, pid, "")
			i := slices.IndexFunc(m.files, func(x winFile) bool { return x.ext == e })
			free := func(name string, ours func(v string) bool) bool {
				if there == nil {
					return true
				}
				v := there(e, name)
				return v == "" || ours(v)
			}
			if free("", func(v string) bool { return winOwnProgID(app, v) }) {
				set(e, "", pid)
			}
			wf := winFile{ext: e, progID: pid}
			if defined && free("Content Type", func(v string) bool { return i >= 0 && m.files[i].mime == v }) {
				set(e, "Content Type", f.MIME)
				wf.mime = f.MIME
			}
			if i >= 0 {
				if old := m.files[i].progID; old != pid && winOwnProgID(app, old) {
					stale = append(stale, winOp{kind: winDelValue, key: winClasses + e + `\OpenWithProgids`, name: old})
					oldPIDs = append(oldPIDs, old)
				}
				m.files[i] = wf
			} else {
				m.files = append(m.files, wf)
			}
		}
	}
	sort.Strings(m.schemes)
	sort.Slice(m.files, func(i, j int) bool { return m.files[i].ext < m.files[j].ext })
	sort.Strings(oldPIDs)
	for i, p := range oldPIDs {
		if (i == 0 || oldPIDs[i-1] != p) && !slices.ContainsFunc(m.files, func(f winFile) bool { return f.progID == p }) {
			stale = append(stale, winOp{kind: winDelTree, key: winClasses + p})
		}
	}
	key := winManifestKey + app.ID
	stale = append(stale,
		winOp{kind: winSet, key: key, name: "Schemes", data: m.schemesValue()},
		winOp{kind: winSet, key: key, name: "Files", data: m.filesValue()})
	return append(stale, ops...), m, nil
}

// winUnregisterPlan returns the registry changes that undo what the
// manifest m records for app. A scheme key is deleted only while it
// still names app as its owner, and an extension's default and Content
// Type only while they still hold what Register set; the
// extension's keys go when nothing else is left in them. Entries no
// Register could have written (an extension or a ProgID of
// another form, a key path) are skipped.
func winUnregisterPlan(app App, m winManifest) []winOp {
	var ops []winOp
	for _, s := range m.schemes {
		if checkScheme(s) != nil {
			continue
		}
		ops = append(ops, winOp{kind: winDelTree, key: winClasses + s, name: winOwner, data: app.ID, guarded: true})
	}
	progIDs := map[string]bool{}
	for _, f := range m.files {
		if winExt("*"+f.ext) != f.ext || !winOwnProgID(app, f.progID) {
			continue
		}
		ops = append(ops,
			winOp{kind: winDelValue, key: winClasses + f.ext + `\OpenWithProgids`, name: f.progID},
			winOp{kind: winDelValue, key: winClasses + f.ext, name: "", data: f.progID, guarded: true})
		if f.mime != "" {
			ops = append(ops, winOp{kind: winDelValue, key: winClasses + f.ext, name: "Content Type", data: f.mime, guarded: true})
		}
		ops = append(ops,
			winOp{kind: winDelEmpty, key: winClasses + f.ext + `\OpenWithProgids`},
			winOp{kind: winDelEmpty, key: winClasses + f.ext})
		progIDs[f.progID] = true
	}
	var pids []string
	for p := range progIDs {
		pids = append(pids, p)
	}
	sort.Strings(pids)
	for _, p := range pids {
		ops = append(ops, winOp{kind: winDelTree, key: winClasses + p})
	}
	return append(ops, winOp{kind: winDelTree, key: winManifestKey + app.ID})
}
