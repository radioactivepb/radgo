// Package fontset is a build placeholder for radlib's font/fontset, which
// is now on main. This package is a placeholder until web/layout switches
// to font/fontset. It declares only the names web/layout's signatures
// mention, with the same spelling and meaning, so that the layout sketch
// builds and reads as it will once web/layout switches to font/fontset.
//
// When web/layout switches, it imports
// "git.radon.win/radon/radgo/radlib/internal/sketch/font/fontset" instead and this directory
// is deleted; no layout signature changes. Do not use it for anything
// else: every type here is empty and every method panics.
//
// EXPERIMENTAL, WORK IN PROGRESS: placeholder for the web/layout sketch.
package fontset

// Library is font/fontset.Library: the installed fonts, shared by every
// document of a process.
type Library struct{ _ [0]func() }

// Options is font/fontset.Options (font directories, fontconfig,
// generic family overrides, limits); the zero value scans the platform's
// default directories.
type Options struct{}

// New is font/fontset.New.
func New(opt Options) (*Library, error) { panic("placeholder for font/fontset") }

// SetOptions is font/fontset.SetOptions, reduced to the fields the layout
// quick start uses. The real type also has Fetch, Clock, Notify, Lang and
// Timeline.
type SetOptions struct {
	Library *Library
	Notify  func()
}

// NewSet is font/fontset.NewSet.
func NewSet(opt SetOptions) (*Set, error) { panic("placeholder for font/fontset") }

// Close is font/fontset.Set.Close.
func (s *Set) Close() { panic("placeholder for font/fontset") }

// Set is font/fontset.Set: the fonts of one document (@font-face faces
// and their load state over a shared, process-wide Library). In
// font/fontset it is safe for concurrent use.
type Set struct{ _ [0]func() }

// Match is font/fontset.Set.Match: it resolves a Description to a List.
func (s *Set) Match(d *Description) *List { panic("placeholder for font/fontset") }

// TakeChanges is font/fontset.Set.TakeChanges: which families loaded,
// failed or changed display period since the last call.
func (s *Set) TakeChanges() Changes { panic("placeholder for font/fontset") }

// Ready is font/fontset.Set.Ready: closed when no font load is pending.
func (s *Set) Ready() <-chan struct{} { panic("placeholder for font/fontset") }

// Description is font/fontset.Description: an element's computed font
// properties (families, size in CSS px, weight, width, slant, synthesis
// forbid-bits, variants, feature and variation settings, language).
type Description struct{ _ [0]func() }

// List is font/fontset.List: one Description resolved to faces, with
// FirstAvailable and Runs.
type List struct{ _ [0]func() }

// UsedFont is font/fontset.UsedFont: a font at a size with its
// synthesis, features and metrics. Immutable; compared by pointer.
type UsedFont struct{ _ [0]func() }

// Changes is font/fontset.Changes: Families, AllFamilies and Generation.
type Changes struct {
	Families    []string
	AllFamilies bool
	Generation  uint64
}
