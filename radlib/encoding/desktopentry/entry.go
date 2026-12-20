package desktopentry

import "sort"

// Entry is the common content of an application's [Desktop Entry]
// group. Fields left empty are not written.
type Entry struct {
	Type            string // "Application", "Link" or "Directory"
	Name            string
	GenericName     string
	Comment         string
	Icon            string
	Exec            string // see QuoteExec and QuoteArgs
	TryExec         string
	Path            string // working directory
	URL             string // for Type=Link
	Terminal        bool
	NoDisplay       bool
	Hidden          bool
	StartupNotify   bool
	StartupWMClass  string
	DBusActivatable bool
	Categories      []string
	MimeType        []string
	Keywords        []string
	OnlyShowIn      []string
	NotShowIn       []string
	// Actions are the extra entries a menu or task bar offers ("New
	// Window"), each written as a [Desktop Action ID] group.
	Actions []Action
	// Extra holds other keys, such as X-GNOME-Autostart-enabled.
	Extra map[string]string
}

// Action is a desktop action.
type Action struct {
	ID, Name, Icon, Exec string
}

// File converts e to a File with a [Desktop Entry] group (Version 1.5)
// and its actions. An action whose ID has a line break is left out, and
// File.WriteTo leaves out an Extra key that is not a writable key name.
func (e *Entry) File() *File {
	f := &File{}
	g := f.AddGroup("Desktop Entry")
	typ := e.Type
	if typ == "" {
		typ = "Application"
	}
	g.Set("Type", typ)
	g.Set("Version", "1.5")
	set := func(k, v string) {
		if v != "" {
			g.Set(k, v)
		}
	}
	setBool := func(k string, v bool) {
		if v {
			g.Set(k, "true")
		}
	}
	set("Name", e.Name)
	set("GenericName", e.GenericName)
	set("Comment", e.Comment)
	set("Icon", e.Icon)
	set("Exec", e.Exec)
	set("TryExec", e.TryExec)
	set("Path", e.Path)
	set("URL", e.URL)
	setBool("Terminal", e.Terminal)
	setBool("NoDisplay", e.NoDisplay)
	setBool("Hidden", e.Hidden)
	setBool("StartupNotify", e.StartupNotify)
	set("StartupWMClass", e.StartupWMClass)
	setBool("DBusActivatable", e.DBusActivatable)
	g.SetStrings("Categories", e.Categories)
	g.SetStrings("MimeType", e.MimeType)
	g.SetStrings("Keywords", e.Keywords)
	g.SetStrings("OnlyShowIn", e.OnlyShowIn)
	g.SetStrings("NotShowIn", e.NotShowIn)
	// An action whose group could not be written is not listed either.
	var actions []Action
	var ids []string
	for _, a := range e.Actions {
		if writableGroup(a.ID) {
			actions = append(actions, a)
			ids = append(ids, a.ID)
		}
	}
	g.SetStrings("Actions", ids)
	// Set scans the group, so many extra keys would cost quadratic time.
	at := map[string]int{}
	for i, l := range g.lines {
		at[l.key] = i
	}
	for _, k := range sortedKeys(e.Extra) {
		if i, ok := at[k]; ok {
			g.lines[i].value = e.Extra[k]
			continue
		}
		at[k] = len(g.lines)
		g.lines = append(g.lines, line{key: k, value: e.Extra[k]})
	}
	made := map[string]*Group{}
	for _, a := range actions {
		ag := made[a.ID]
		if ag == nil {
			ag = &Group{Name: "Desktop Action " + a.ID} // f is new: no scan for an existing one
			f.Groups = append(f.Groups, ag)
			made[a.ID] = ag
		}
		ag.Set("Name", a.Name)
		if a.Icon != "" {
			ag.Set("Icon", a.Icon)
		}
		if a.Exec != "" {
			ag.Set("Exec", a.Exec)
		}
	}
	return f
}

// Entry reads the [Desktop Entry] group of f (unlocalised values), or
// returns nil if there is none. An action listed twice in Actions is
// returned once.
func (f *File) Entry() *Entry {
	g := f.Group("Desktop Entry")
	if g == nil {
		return nil
	}
	get := func(k string) string { v, _ := g.Get(k); return v }
	e := &Entry{
		Type: get("Type"), Name: get("Name"), GenericName: get("GenericName"), Comment: get("Comment"),
		Icon: get("Icon"), Exec: get("Exec"), TryExec: get("TryExec"), Path: get("Path"), URL: get("URL"),
		Terminal: g.Bool("Terminal"), NoDisplay: g.Bool("NoDisplay"), Hidden: g.Bool("Hidden"),
		StartupNotify: g.Bool("StartupNotify"), StartupWMClass: get("StartupWMClass"),
		DBusActivatable: g.Bool("DBusActivatable"),
		Categories:      g.Strings("Categories"), MimeType: g.Strings("MimeType"), Keywords: g.Strings("Keywords"),
		OnlyShowIn: g.Strings("OnlyShowIn"), NotShowIn: g.Strings("NotShowIn"),
	}
	known := map[string]bool{"Version": true, "Actions": true}
	for _, k := range []string{"Type", "Name", "GenericName", "Comment", "Icon", "Exec", "TryExec", "Path", "URL",
		"Terminal", "NoDisplay", "Hidden", "StartupNotify", "StartupWMClass", "DBusActivatable",
		"Categories", "MimeType", "Keywords", "OnlyShowIn", "NotShowIn"} {
		known[k] = true
	}
	// One pass over the lines and groups, so that a file with many keys
	// or actions costs linear time.
	first := map[string]string{}
	for _, l := range g.lines {
		if l.key != "" && l.locale == "" {
			if _, ok := first[l.key]; !ok {
				first[l.key] = l.value
			}
		}
	}
	for _, k := range g.Keys() {
		if !known[k] {
			if e.Extra == nil {
				e.Extra = map[string]string{}
			}
			e.Extra[k] = first[k]
		}
	}
	groups := map[string]*Group{}
	for _, gr := range f.Groups {
		if _, ok := groups[gr.Name]; !ok {
			groups[gr.Name] = gr
		}
	}
	seen := map[string]bool{}
	for _, id := range g.Strings("Actions") {
		ag := groups["Desktop Action "+id]
		if ag == nil || seen[id] {
			continue
		}
		seen[id] = true
		a := Action{ID: id}
		a.Name, _ = ag.Get("Name")
		a.Icon, _ = ag.Get("Icon")
		a.Exec, _ = ag.Get("Exec")
		e.Actions = append(e.Actions, a)
	}
	return e
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
