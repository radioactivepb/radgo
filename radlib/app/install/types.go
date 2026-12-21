package install

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/sys/assoc"
)

// assocHost is how Install and Uninstall reach sys/assoc, so tests on
// Windows and macOS can run without touching the user's registrations.
type assocHost struct {
	register   func(ctx context.Context, app assoc.App, t assoc.Types) error
	unregister func(ctx context.Context, app assoc.App) error
}

var assocSys = assocHost{register: assoc.RegisterContext, unregister: assoc.UnregisterContext}

// normTypes returns t with empty lists as nil, so that equal sets
// compare equal after a trip through the record.
func normTypes(t assoc.Types) assoc.Types {
	var n assoc.Types
	if len(t.Schemes) > 0 {
		n.Schemes = slices.Clone(t.Schemes)
	}
	for _, f := range t.Files {
		if len(f.Patterns) == 0 {
			f.Patterns = nil
		} else {
			f.Patterns = slices.Clone(f.Patterns)
		}
		n.Files = append(n.Files, f)
	}
	return n
}

func emptyTypes(t *assoc.Types) bool {
	return t == nil || len(t.Schemes)+len(t.Files) == 0
}

// sameTypes reports whether the recorded set equals t.
func sameTypes(rec *assoc.Types, t assoc.Types) bool {
	if emptyTypes(rec) || emptyTypes(&t) {
		return emptyTypes(rec) == emptyTypes(&t)
	}
	a, err1 := json.Marshal(normTypes(*rec))
	b, err2 := json.Marshal(normTypes(t))
	return err1 == nil && err2 == nil && bytes.Equal(a, b)
}

// typesPlan says what Install does with file types and URL schemes.
//
// The record lists the set Install registered last. When the set is the
// same (a reinstall or an update that adds no type), Install registers
// nothing: registering makes the program the default again, which would
// undo the user's own choice of default app. When the set changed,
// Install unregisters the old one first, so a type a newer version
// dropped does not stay registered, and then registers the new set.
type typesPlan struct {
	unregister bool // remove every registration of the app first
	register   bool // register App.Types
}

func planTypes(rec *assoc.Types, t assoc.Types) typesPlan {
	if sameTypes(rec, t) {
		return typesPlan{}
	}
	return typesPlan{unregister: !emptyTypes(rec), register: !emptyTypes(&t)}
}

// unregisterOld is the first half of p: it runs before Install writes
// the menu entry, which sys/assoc changes in place on Linux. The record
// forgets the old set once it is unregistered, so an install that stops
// part way registers again next time, and one whose unregister failed
// unregisters again. Uninstall unregisters whatever the record says.
func unregisterOld(ctx context.Context, w *writer, p typesPlan, app assoc.App) error {
	if !p.unregister {
		return nil
	}
	if err := assocSys.unregister(ctx, app); err != nil {
		return err // the record keeps the old set: the next Install tries again
	}
	w.rec.Types = nil
	return w.save()
}

// registerNew is the second half of p. The record names the new set only
// once it is registered. extra are types the program registered itself
// at run time (MIME names, "x-scheme-handler/<scheme>" for a scheme)
// that the unregister of a changed set removed: they are registered
// again with the set but not recorded as Install's.
func registerNew(ctx context.Context, w *writer, p typesPlan, app assoc.App, t assoc.Types, extra []string) error {
	all := withExtra(t, extra)
	if !p.register && emptyTypes(&all) {
		return nil
	}
	if err := assocSys.register(ctx, app, all); err != nil {
		return err
	}
	if !p.register {
		return nil
	}
	n := normTypes(t)
	w.rec.Types = &n
	return w.save()
}

// mimeNames are the names a desktop file's MimeType lists for t.
func mimeNames(t *assoc.Types) []string {
	if t == nil {
		return nil
	}
	var out []string
	for _, s := range t.Schemes {
		out = append(out, "x-scheme-handler/"+strings.ToLower(s))
	}
	for _, f := range t.Files {
		out = append(out, f.MIME)
	}
	return out
}

// runtimeTypes are the names in listed (a desktop file's MimeType) that
// the recorded set old does not account for: the program registered
// them itself.
func runtimeTypes(listed []string, old *assoc.Types) []string {
	known := mimeNames(old)
	var out []string
	for _, m := range listed {
		if !slices.Contains(known, m) && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

// withExtra returns t plus the names in extra it does not already hold.
func withExtra(t assoc.Types, extra []string) assoc.Types {
	have := mimeNames(&t)
	t = normTypes(t)
	for _, m := range extra {
		if slices.Contains(have, m) {
			continue
		}
		if s, ok := strings.CutPrefix(m, "x-scheme-handler/"); ok {
			t.Schemes = append(t.Schemes, s)
		} else {
			t.Files = append(t.Files, assoc.FileType{MIME: m})
		}
		have = append(have, m)
	}
	return t
}
