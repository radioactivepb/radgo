package assoc

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// winPlanByType stands in for mime.ExtensionsByType.
func winPlanByType(m string) ([]string, error) {
	switch m {
	case "image/png":
		return []string{".png", ".PNG"}, nil
	case "text/plain":
		return []string{".txt", ".tar.gz"}, nil
	}
	return nil, nil
}

// winPlanValues maps "key|name" to the data of every winSet op.
func winPlanValues(ops []winOp) map[string]string {
	m := map[string]string{}
	for _, op := range ops {
		if op.kind == winSet {
			m[op.key+"|"+op.name] = op.data
		}
	}
	return m
}

func TestWinRegisterPlan(t *testing.T) {
	app := App{ID: "org.example.App", Name: "Example"}
	cmd := []string{`C:\Program Files\Example\example.exe`, "--open"}
	types := Types{
		Schemes: []string{"Example"},
		Files: []FileType{
			{MIME: "application/x-example", Patterns: []string{"*.ex", "*.EXB", "Makefile", "*.tar.gz"}, Description: "Example document"},
			{MIME: "image/png", Icon: `C:\icons\png.ico`},
		},
	}
	ops, m, err := winRegisterPlan(app, cmd, types, winPlanByType, winManifest{})
	if err != nil {
		t.Fatal(err)
	}
	command := `"C:\Program Files\Example\example.exe" "--open" "%1"`
	icon := `C:\Program Files\Example\example.exe,0`
	want := map[string]string{
		`Software\Classes\example|`:                                 "URL:Example",
		`Software\Classes\example|URL Protocol`:                     "",
		`Software\Classes\example|RadlibAssocApp`:                   "org.example.App",
		`Software\Classes\example\DefaultIcon|`:                     icon,
		`Software\Classes\example\shell\open\command|`:              command,
		`Software\Classes\org.example.App.ex|`:                      "Example document",
		`Software\Classes\org.example.App.ex\DefaultIcon|`:          icon,
		`Software\Classes\org.example.App.ex\shell\open\command|`:   command,
		`Software\Classes\.ex|`:                                     "org.example.App.ex",
		`Software\Classes\.ex|Content Type`:                         "application/x-example",
		`Software\Classes\.ex\OpenWithProgids|org.example.App.ex`:   "",
		`Software\Classes\.exb|`:                                    "org.example.App.ex",
		`Software\Classes\.exb|Content Type`:                        "application/x-example",
		`Software\Classes\.exb\OpenWithProgids|org.example.App.ex`:  "",
		`Software\Classes\org.example.App.png|`:                     "image/png",
		`Software\Classes\org.example.App.png\DefaultIcon|`:         `C:\icons\png.ico`,
		`Software\Classes\org.example.App.png\shell\open\command|`:  command,
		`Software\Classes\.png|`:                                    "org.example.App.png",
		`Software\Classes\.png\OpenWithProgids|org.example.App.png`: "",
		`Software\radlib\assoc\org.example.App|Schemes`:             "example",
		`Software\radlib\assoc\org.example.App|Files`:               ".ex=org.example.App.ex=application/x-example;.exb=org.example.App.ex=application/x-example;.png=org.example.App.png=",
	}
	got := winPlanValues(ops)
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Errorf("%s = %q (set %v), want %q", k, g, ok, v)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("unexpected value %s = %q", k, got[k])
		}
	}
	if len(ops) != len(got) {
		t.Errorf("%d ops for %d values: a value is set twice or an op is not a set", len(ops), len(got))
	}
	if !slices.Equal(m.schemes, []string{"example"}) || len(m.files) != 3 {
		t.Errorf("manifest = %+v", m)
	}
}

func TestWinRegisterPlanMerge(t *testing.T) {
	app := App{ID: "org.example.App"}
	prev := parseWinManifest("zed", ".ex=org.example.App.ex=application/x-example;.old=org.example.App.old=")
	prevFiles := slices.Clone(prev.files)
	_, m, err := winRegisterPlan(app, []string{`C:\a.exe`}, Types{
		Schemes: []string{"alpha", "zed"},
		Files:   []FileType{{MIME: "text/x-new", Patterns: []string{"*.ex"}}},
	}, winPlanByType, prev)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.schemesValue(); got != "alpha;zed" {
		t.Errorf("schemes = %q", got)
	}
	if got, want := m.filesValue(), ".ex=org.example.App.ex=text/x-new;.old=org.example.App.old="; got != want {
		t.Errorf("files = %q, want %q", got, want)
	}
	if !slices.Equal(prev.files, prevFiles) {
		t.Error("the previous manifest was changed")
	}
}

func TestWinRegisterPlanRefuses(t *testing.T) {
	ok := App{ID: "org.example.App"}
	cmd := []string{`C:\a.exe`}
	for name, c := range map[string]struct {
		app   App
		cmd   []string
		types Types
	}{
		"empty ID":       {App{}, cmd, Types{}},
		"ID with ;":      {App{ID: "a;b"}, cmd, Types{}},
		"bad scheme":     {ok, cmd, Types{Schemes: []string{"1x"}}},
		"no MIME":        {ok, cmd, Types{Files: []FileType{{Patterns: []string{"*.ex"}}}}},
		"bad MIME":       {ok, cmd, Types{Files: []FileType{{MIME: "a=b/c", Patterns: []string{"*.ex"}}}}},
		"no extension":   {ok, cmd, Types{Files: []FileType{{MIME: "application/x-unknown", Patterns: []string{"README"}}}}},
		"percent in exe": {ok, []string{`C:\100%\a.exe`}, Types{}},
		"empty command":  {ok, nil, Types{}},
	} {
		if ops, _, err := winRegisterPlan(c.app, c.cmd, c.types, winPlanByType, winManifest{}); err == nil {
			t.Errorf("%s: accepted, %d ops", name, len(ops))
		}
	}
	boom := errors.New("boom")
	_, _, err := winRegisterPlan(ok, cmd, Types{Files: []FileType{{MIME: "image/png"}}},
		func(string) ([]string, error) { return nil, boom }, winManifest{})
	if !errors.Is(err, boom) {
		t.Errorf("lookup error = %v", err)
	}
}

func TestWinExts(t *testing.T) {
	exts, defined, err := winExts(FileType{MIME: "text/plain"}, winPlanByType)
	if err != nil || defined || !slices.Equal(exts, []string{".txt"}) {
		t.Errorf("known type: %v %v %v", exts, defined, err)
	}
	exts, _, _ = winExts(FileType{MIME: "image/png"}, winPlanByType)
	if !slices.Equal(exts, []string{".png"}) {
		t.Errorf("case duplicates: %v", exts)
	}
	for p, want := range map[string]string{
		"*.ex": ".ex", "*.EX": ".ex", "*.a-b_c+d~": ".a-b_c+d~", "*.tar.gz": "", "*.": "", "x.ex": "",
		"*.e x": "", "*.e;x": "", `*.e\x`: "", "*.e*": "", "*.é": "", "": "",
	} {
		if got := winExt(p); got != want {
			t.Errorf("winExt(%q) = %q, want %q", p, got, want)
		}
	}
}

func TestWinQuote(t *testing.T) {
	// The results syscall.EscapeArg gives on Windows, quoted throughout.
	for in, want := range map[string]string{
		``:                 `""`,
		`a`:                `"a"`,
		`C:\Program Files`: `"C:\Program Files"`,
		`a"b`:              `"a\"b"`,
		`a\"b`:             `"a\\\"b"`,
		`a\\"b`:            `"a\\\\\"b"`,
		`a\`:               `"a\\"`,
		`\\srv\share\`:     `"\\srv\share\\"`,
	} {
		if got := winQuote(in); got != want {
			t.Errorf("winQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestWinIcon(t *testing.T) {
	exe := `C:\a.exe`
	for _, c := range []struct {
		icons []string
		want  string
	}{
		{nil, `C:\a.exe,0`},
		{[]string{"text-x-generic"}, `C:\a.exe,0`},
		{[]string{`C:\i\a.png`}, `C:\a.exe,0`},
		{[]string{"", `D:\i\a.ICO`}, `D:\i\a.ICO`},
		{[]string{`\\srv\i\a.ico`}, `\\srv\i\a.ico`},
		{[]string{`rel\a.ico`}, `C:\a.exe,0`},
	} {
		if got := winIcon(exe, c.icons...); got != c.want {
			t.Errorf("winIcon(%q) = %q, want %q", c.icons, got, c.want)
		}
	}
}

func TestWinUnregisterPlan(t *testing.T) {
	app := App{ID: "org.example.App"}
	m := parseWinManifest("example;;", ".ex=org.example.App.ex=application/x-example;.exb=org.example.App.ex=application/x-example;.png=org.example.App.png=;broken;.x==")
	ops := winUnregisterPlan(app, m)
	var got []string
	for _, op := range ops {
		s := []string{"set", "delvalue", "deltree", "delempty"}[op.kind] + " " + op.key
		if op.kind == winDelValue {
			s += "|" + op.name
		}
		if op.guarded {
			s += " if " + op.name + "=" + op.data
		}
		got = append(got, s)
	}
	want := []string{
		`deltree Software\Classes\example if RadlibAssocApp=org.example.App`,
		`delvalue Software\Classes\.ex\OpenWithProgids|org.example.App.ex`,
		`delvalue Software\Classes\.ex| if =org.example.App.ex`,
		`delvalue Software\Classes\.ex|Content Type if Content Type=application/x-example`,
		`delempty Software\Classes\.ex\OpenWithProgids`,
		`delempty Software\Classes\.ex`,
		`delvalue Software\Classes\.exb\OpenWithProgids|org.example.App.ex`,
		`delvalue Software\Classes\.exb| if =org.example.App.ex`,
		`delvalue Software\Classes\.exb|Content Type if Content Type=application/x-example`,
		`delempty Software\Classes\.exb\OpenWithProgids`,
		`delempty Software\Classes\.exb`,
		`delvalue Software\Classes\.png\OpenWithProgids|org.example.App.png`,
		`delvalue Software\Classes\.png| if =org.example.App.png`,
		`delempty Software\Classes\.png\OpenWithProgids`,
		`delempty Software\Classes\.png`,
		`deltree Software\Classes\org.example.App.ex`,
		`deltree Software\Classes\org.example.App.png`,
		`deltree Software\radlib\assoc\org.example.App`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("plan:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if ops := winUnregisterPlan(app, winManifest{}); len(ops) != 1 {
		t.Errorf("empty manifest: %d ops, want the manifest key only", len(ops))
	}
}

// winPlanLines renders ops for comparison, as TestWinUnregisterPlan does.
func winPlanLines(ops []winOp) []string {
	var got []string
	for _, op := range ops {
		s := []string{"set", "delvalue", "deltree", "delempty"}[op.kind] + " " + op.key
		if op.kind != winDelTree && op.kind != winDelEmpty {
			s += "|" + op.name
		}
		if op.kind == winSet {
			s += "=" + op.data
		}
		if op.guarded {
			s += " if " + op.name + "=" + op.data
		}
		got = append(got, s)
	}
	return got
}

// The manifest is written before any key, so a registration that stops
// part way can still be undone.
func TestWinRegisterPlanManifestFirst(t *testing.T) {
	ops, _, err := winRegisterPlan(App{ID: "org.example.App"}, []string{`C:\a.exe`},
		Types{Schemes: []string{"example"}, Files: []FileType{{MIME: "application/x-example", Patterns: []string{"*.ex"}}}},
		winPlanByType, winManifest{})
	if err != nil {
		t.Fatal(err)
	}
	got := winPlanLines(ops)
	if len(got) < 2 || !strings.HasPrefix(got[0], `set Software\radlib\assoc\org.example.App|Schemes=`) ||
		!strings.HasPrefix(got[1], `set Software\radlib\assoc\org.example.App|Files=`) {
		t.Errorf("plan does not start with the manifest:\n%s", strings.Join(got, "\n"))
	}
}

// When an extension's ProgID changes (its type's first extension
// changed), the old OpenWithProgids entry goes, and the old ProgID too
// once no extension names it; both before the manifest is rewritten.
func TestWinRegisterPlanProgIDChange(t *testing.T) {
	app := App{ID: "org.example.App"}
	prev := parseWinManifest("", ".ex=org.example.App.ex=application/x-example;.exb=org.example.App.ex=application/x-example;.png=org.example.App.png=")
	ops, m, err := winRegisterPlan(app, []string{`C:\a.exe`},
		Types{Files: []FileType{{MIME: "application/x-example", Patterns: []string{"*.new", "*.ex", "*.exb"}}}},
		winPlanByType, prev)
	if err != nil {
		t.Fatal(err)
	}
	got := winPlanLines(ops)
	want := []string{
		`delvalue Software\Classes\.ex\OpenWithProgids|org.example.App.ex`,
		`delvalue Software\Classes\.exb\OpenWithProgids|org.example.App.ex`,
		`deltree Software\Classes\org.example.App.ex`,
		`set Software\radlib\assoc\org.example.App|Schemes=`,
		`set Software\radlib\assoc\org.example.App|Files=.ex=org.example.App.new=application/x-example;.exb=org.example.App.new=application/x-example;.new=org.example.App.new=application/x-example;.png=org.example.App.png=`,
	}
	if len(got) < len(want) || !slices.Equal(got[:len(want)], want) {
		t.Errorf("plan:\n%s\nwant it to start:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got := m.filesValue(); !strings.Contains(got, ".ex=org.example.App.new=") {
		t.Errorf("manifest %q", got)
	}

	// Only one of two extensions moves: the old ProgID stays for the other.
	ops, _, err = winRegisterPlan(app, []string{`C:\a.exe`},
		Types{Files: []FileType{{MIME: "application/x-other", Patterns: []string{"*.exb"}}}},
		winPlanByType, prev)
	if err != nil {
		t.Fatal(err)
	}
	got = winPlanLines(ops)
	if !slices.Contains(got, `delvalue Software\Classes\.exb\OpenWithProgids|org.example.App.ex`) {
		t.Errorf("old OpenWithProgids entry kept:\n%s", strings.Join(got, "\n"))
	}
	for _, l := range got {
		if l == `deltree Software\Classes\org.example.App.ex` {
			t.Errorf("ProgID still named by .ex deleted:\n%s", strings.Join(got, "\n"))
		}
	}

	// A foreign ProgID in an edited manifest is left alone.
	ops, _, _ = winRegisterPlan(app, []string{`C:\a.exe`},
		Types{Files: []FileType{{MIME: "application/x-example", Patterns: []string{"*.ex"}}}},
		winPlanByType, parseWinManifest("", ".ex=txtfile="))
	for _, l := range winPlanLines(ops) {
		if strings.Contains(l, "txtfile") {
			t.Errorf("touched a foreign ProgID: %s", l)
		}
	}
}

// Unregister deletes only ProgIDs of the form Register makes and
// extensions it could have written, whatever the manifest says.
func TestWinUnregisterPlanGuard(t *testing.T) {
	app := App{ID: "org.example.App"}
	m := parseWinManifest(`a\b;ok`, `.ex=txtfile=;.ex=org.example.App;.ex=org.example.App.ex\..\..\x=;.ex=org.example.AppX.ex=;.ex=org.example.App.Sub.ex=;\x=org.example.App.ex=;.ok=org.example.App.ok=`)
	got := winPlanLines(winUnregisterPlan(app, m))
	want := []string{
		`deltree Software\Classes\ok if RadlibAssocApp=org.example.App`,
		`delvalue Software\Classes\.ok\OpenWithProgids|org.example.App.ok`,
		`delvalue Software\Classes\.ok| if =org.example.App.ok`,
		`delempty Software\Classes\.ok\OpenWithProgids`,
		`delempty Software\Classes\.ok`,
		`deltree Software\Classes\org.example.App.ok`,
		`deltree Software\radlib\assoc\org.example.App`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("plan:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Scheme names that are shell classes are refused.
func TestWinRegisterPlanShellClassScheme(t *testing.T) {
	app := App{ID: "org.example.App"}
	for _, s := range []string{"file", "Folder", "directory", "drive", "exefile", "lnkfile", "batfile", "cmdfile", "comfile",
		"http", "HTTPS", "mailto", "ms-settings", "shell", "txtfile", "x-myfile"} {
		_, _, err := winRegisterPlan(app, []string{`C:\a.exe`}, Types{Schemes: []string{s}}, winPlanByType, winManifest{})
		if err == nil || !strings.Contains(err.Error(), "Windows shell class") {
			t.Errorf("scheme %q: %v, want a shell class error", s, err)
		}
	}
	for _, s := range []string{"example", "files", "web+app", "filer"} {
		if _, _, err := winRegisterPlan(app, []string{`C:\a.exe`}, Types{Schemes: []string{s}}, winPlanByType, winManifest{}); err != nil {
			t.Errorf("scheme %q: %v", s, err)
		}
	}
}

// winOwnProgID accepts only <App.ID>.<ext> with one plain extension: not a
// ProgID of an app whose ID extends this one, nor a path.
func TestWinOwnProgID(t *testing.T) {
	app := App{ID: "org.example.App"}
	for pid, want := range map[string]bool{
		"org.example.App.ex":     true,
		"org.example.App.tar-gz": true,
		"org.example.App.":       false,
		"org.example.App":        false,
		"org.example.AppX.ex":    false,
		"org.example.App.Sub.ex": false,
		"org.example.App.ex.":    false,
		"org.example.App.ex\\..": false,
		"org.example.App.ex/x":   false,
		"txtfile":                false,
	} {
		if got := winOwnProgID(app, pid); got != want {
			t.Errorf("winOwnProgID(%q) = %v, want %v", pid, got, want)
		}
	}
}

// For all users there is no user's own key over what others wrote, so what
// is there of other programs stays.
func TestWinRegisterPlanAllUsers(t *testing.T) {
	app := App{ID: "org.example.Pad", Name: "Pad"}
	types := Types{
		Schemes: []string{"pad", "other"},
		Files: []FileType{
			{MIME: "text/x-pad", Patterns: []string{"*.pad"}},
			{MIME: "application/json", Patterns: []string{"*.json"}},
		},
	}
	there := map[string]string{
		"other|":                    "URL:Other",
		".json|":                    "jsonfile",
		".json|Content Type":        "application/json",
		"other|" + winOwner:         "org.example.Other",
		`other\shell\open\command|`: `"C:\other.exe" "%1"`,
	}
	ops, m, err := winRegisterPlanFor(app, []string{`C:\pad.exe`}, types, winPlanByType, winManifest{},
		func(key, name string) string { return there[key+"|"+name] })
	if err != nil {
		t.Fatal(err)
	}
	if got, want := m.schemesValue(), "pad"; got != want {
		t.Errorf("schemes %q, want %q", got, want)
	}
	// No MIME type for .json: Unregister would remove the one that is there.
	if got, want := m.filesValue(), ".json=org.example.Pad.json=;.pad=org.example.Pad.pad=text/x-pad"; got != want {
		t.Errorf("files %q, want %q", got, want)
	}
	for _, op := range ops {
		if op.key == winClasses+".json" || strings.HasPrefix(op.key, winClasses+"other") {
			t.Errorf("changes %s, value %q", op.key, op.name)
		}
	}
}

// What a user's own registry says of a MIME type does not count for all
// users.
func TestCheckAllUsers(t *testing.T) {
	bare := Types{Files: []FileType{{MIME: "text/x-pad"}}}
	if err := CheckWindows(bare); err != nil {
		t.Error(err)
	}
	if err := CheckAllUsers(bare); err == nil || !strings.Contains(err.Error(), "text/x-pad") {
		t.Errorf("no pattern: %v", err)
	}
	if err := CheckAllUsers(Types{Schemes: []string{"pad"}, Files: []FileType{{MIME: "text/x-pad", Patterns: []string{"*.pad"}}}}); err != nil {
		t.Error(err)
	}
}
