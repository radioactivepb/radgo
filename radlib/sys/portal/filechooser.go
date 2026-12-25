//go:build unix

package portal

import (
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

const ifFileChooser = "org.freedesktop.portal.FileChooser"

// Filter is a named file type for a file dialog; a file matches when it
// matches any of the glob patterns (such as "*.png", case-sensitive) or
// MIME types (such as "image/png" or "image/*"). A Filter with neither
// matches every file (the portal itself refuses an empty one).
//
// KDE's dialog (Plasma 5.27) takes either patterns or MIME types: when
// any of the filters names a MIME type, it shows one list of all the
// MIME types and drops the patterns of every filter, and it does not
// know wildcards such as "image/*". To be shown right there, give all
// filters patterns only, or all of them exact MIME types.
type Filter struct {
	Name     string
	Patterns []string
	MIMEs    []string
}

func (f Filter) value() []any {
	var rules []any
	for _, p := range f.Patterns {
		rules = append(rules, []any{uint32(0), p})
	}
	for _, m := range f.MIMEs {
		rules = append(rules, []any{uint32(1), m})
	}
	if rules == nil {
		rules = []any{[]any{uint32(0), "*"}}
	}
	return []any{f.Name, rules}
}

func filterFrom(v any) (Filter, bool) {
	t, _ := v.([]any)
	if len(t) != 2 {
		return Filter{}, false
	}
	var f Filter
	f.Name, _ = t[0].(string)
	rules, _ := t[1].([]any)
	for _, r := range rules {
		rt, _ := r.([]any)
		if len(rt) != 2 {
			continue
		}
		kind, _ := rt[0].(uint32)
		s, _ := rt[1].(string)
		if kind == 0 {
			f.Patterns = append(f.Patterns, s)
		} else {
			f.MIMEs = append(f.MIMEs, s)
		}
	}
	return f, true
}

// FileOptions configures a file dialog. Every field may be left zero,
// and a nil *FileOptions is the same as a zero one.
type FileOptions struct {
	// Parent identifies the window the dialog belongs to: "x11:XID" or
	// "wayland:HANDLE" (an xdg-foreign export handle).
	Parent      string
	Title       string
	AcceptLabel string // the accept button's label, with an optional _mnemonic
	NotModal    bool   // don't block the parent window while open
	Filters     []Filter
	// Filter is the filter selected at first, by index into Filters
	// (-1 or out of range for the portal's choice). Zero picks the
	// first filter.
	Filter int
	// Folder is the folder to start in. KDE's dialog (Plasma 5.27)
	// ignores it for OpenFolder.
	Folder string
	// Multiple lets the user choose more than one file (OpenFile) or
	// folder (OpenFolder). SaveFile ignores it.
	Multiple bool
}

func (o *FileOptions) options() map[string]any {
	m := map[string]any{}
	if o.AcceptLabel != "" {
		m["accept_label"] = o.AcceptLabel
	}
	if o.NotModal {
		m["modal"] = false
	}
	if len(o.Filters) > 0 {
		fs := make([]any, len(o.Filters))
		for i, f := range o.Filters {
			fs[i] = f.value()
		}
		m["filters"] = dbus.Variant{Sig: "a(sa(us))", Value: fs}
		if o.Filter >= 0 && o.Filter < len(o.Filters) {
			m["current_filter"] = dbus.Variant{Sig: "(sa(us))", Value: o.Filters[o.Filter].value()}
		}
	}
	if o.Folder != "" {
		m["current_folder"] = cstring(o.Folder)
	}
	return m
}

// cstring is a path as the portal's NUL-terminated byte strings.
func cstring(s string) []byte { return append([]byte(s), 0) }

// FileResult is what the user chose.
type FileResult struct {
	// Paths are the chosen files (or folders), as local paths. Files
	// from outside a sandbox's reach come as paths under the document
	// portal's mount.
	Paths []string
	// URIs are the same choices as the portal gave them.
	URIs []string
	// Filter is the filter the user had selected, if any.
	Filter    Filter
	HasFilter bool
}

func fileResult(results map[string]any) (*FileResult, error) {
	r := &FileResult{}
	r.URIs, _ = results["uris"].([]string)
	for _, s := range r.URIs {
		// A local path only: file:///p or file://localhost/p. A file URI
		// naming another host (file://server/etc/passwd) or an opaque
		// one (file:p) is not a path on this machine.
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "file" || u.Opaque != "" || (u.Host != "" && u.Host != "localhost") || !strings.HasPrefix(u.Path, "/") {
			return nil, errors.New("portal: chooser returned a non-file URI: " + s)
		}
		r.Paths = append(r.Paths, u.Path)
	}
	if f, ok := results["current_filter"]; ok {
		r.Filter, r.HasFilter = filterFrom(f)
	}
	return r, nil
}

// OpenFile asks the user to choose a file to open; with o.Multiple, one
// or more files.
func (p *Portal) OpenFile(ctx context.Context, o *FileOptions) (*FileResult, error) {
	if o == nil {
		o = &FileOptions{}
	}
	opts := o.options()
	if o.Multiple {
		opts["multiple"] = true
	}
	res, err := p.request(ctx, ifFileChooser, "OpenFile", "ssa{sv}", opts, o.Parent, o.Title)
	if err != nil {
		return nil, err
	}
	return fileResult(res)
}

// OpenFolder asks the user to choose a folder (FileChooser version 3);
// with o.Multiple, one or more folders.
func (p *Portal) OpenFolder(ctx context.Context, o *FileOptions) (*FileResult, error) {
	if o == nil {
		o = &FileOptions{}
	}
	opts := o.options()
	opts["directory"] = true
	if o.Multiple {
		opts["multiple"] = true
	}
	res, err := p.request(ctx, ifFileChooser, "OpenFile", "ssa{sv}", opts, o.Parent, o.Title)
	if err != nil {
		return nil, err
	}
	return fileResult(res)
}

// SaveFile asks the user where to save a file. name is the suggested
// file name; file, if set, is an existing file being saved again
// ("Save As"), which also sets the starting folder. With file and no
// name the file's own name is suggested. With file, GNOME and GTK show
// the file's name whatever name says.
func (p *Portal) SaveFile(ctx context.Context, o *FileOptions, name, file string) (*FileResult, error) {
	if o == nil {
		o = &FileOptions{}
	}
	opts := o.options()
	if name != "" {
		opts["current_name"] = name
	}
	if file != "" {
		opts["current_file"] = cstring(file)
		// KDE's dialog (5.27), given only the file, suggests its name
		// without the extension. A name that is not UTF-8 cannot go in a
		// D-Bus string; the dialog then works from the file alone.
		if base := filepath.Base(file); name == "" && utf8.ValidString(base) {
			opts["current_name"] = base
		}
	}
	res, err := p.request(ctx, ifFileChooser, "SaveFile", "ssa{sv}", opts, o.Parent, o.Title)
	if err != nil {
		return nil, err
	}
	r, err := fileResult(res)
	if err == nil && len(r.Paths) == 0 {
		err = errors.New("portal: save dialog returned no file")
	}
	return r, err
}
