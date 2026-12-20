package fontset

import (
	"errors"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// Limits bound the resources untrusted input (web fonts and style
// sheets) can use. Zero fields take the DefaultLimits value; negative
// fields are invalid and also take the default (a limit cannot be
// switched off). Sizes are in bytes.
type Limits struct {
	// MaxFontBytes caps one web font as fetched (before WOFF decoding)
	// and, separately, as decoded sfnt: 30 MiB, Chromium's OTS cap.
	MaxFontBytes int
	// MaxDocumentFontBytes caps the decoded web fonts one Set holds at a
	// time: 256 MiB. Loading past it fails the face (fallback is used).
	MaxDocumentFontBytes int64
	// MaxFaces caps the @font-face rules a Set considers: 4096. Later
	// rules are ignored.
	MaxFaces int
	// MaxSourcesPerFace caps src entries read per rule: 32.
	MaxSourcesPerFace int
	// MaxRangesPerFace caps unicode-range entries per rule: 4096.
	MaxRangesPerFace int
	// MaxTables caps the sfnt table directory: 256 tables.
	MaxTables int
	// MaxCmapGroups caps the character map ranges read when building
	// coverage: 1<<16 groups.
	MaxCmapGroups int
	// MaxConcurrentLoads caps fetch-and-decode work in flight per Set: 6.
	MaxConcurrentLoads int
}

// DefaultLimits are the limits used where none are given. Treat it as
// read-only: copy it to change a field.
var DefaultLimits = Limits{
	MaxFontBytes:         30 << 20,
	MaxDocumentFontBytes: 256 << 20,
	MaxFaces:             4096,
	MaxSourcesPerFace:    32,
	MaxRangesPerFace:     4096,
	MaxTables:            256,
	MaxCmapGroups:        1 << 16,
	MaxConcurrentLoads:   6,
}

// ErrRejected is wrapped by every Sanitize error that says the font
// itself is bad (as opposed to a limit or a decoding error from
// font/woff, which are wrapped as they are).
var ErrRejected = errors.New("fontset: font rejected")

// Sanitize checks an untrusted font (WOFF, WOFF2 or plain sfnt bytes)
// and returns it parsed; the Font aliases the decoded bytes. It is the
// gate every web font passes before font/sfnt sees it; installed fonts
// skip it. For a collection, fragment (the url() fragment, without "#")
// selects a face by PostScript name, else by decimal index; empty
// selects the first face; no match is an error.
//
// It decodes WOFF and WOFF2 through font/woff with maxSize
// Limits.MaxFontBytes, then checks, failing closed with an error wrapping
// ErrRejected:
//   - the table directory: at most MaxTables tables, tags unique, every
//     table inside the file, no two tables overlapping;
//   - head (unitsPerEm 16 to 16384, as sfnt checks), maxp (numGlyphs at
//     least 1), hhea and hmtx present and consistent;
//   - outlines present (glyf+loca or CFF ), or colour bitmaps;
//     CFF2 is rejected (sfnt cannot render it);
//   - a cmap with a Unicode or symbol subtable of at most MaxCmapGroups
//     groups;
//   - that sfnt.Parse (or ParseCollection and Font) accepts the result.
//
// It does not rewrite tables (unlike OTS): sfnt, shape and color read
// lazily with bounds checks and their own limits (see the package README
// "Limits"), and no hinting bytecode is ever executed, so rewriting buys
// little. See DESIGN.md "Untrusted fonts" for what is and is not checked.
func Sanitize(b []byte, fragment string, limits *Limits) (*sfnt.Font, error) {
	panic("unimplemented")
}
