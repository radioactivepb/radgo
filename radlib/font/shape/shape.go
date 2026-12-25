// Package shape turns text into positioned glyphs using a font's
// OpenType layout tables (GSUB, GPOS, GDEF and the legacy kern table), or
// Apple's morx table where a font has that and no GSUB, as Apple Color
// Emoji does.
//
// It is a port of HarfBuzz's OpenType shaper (hb-ot-shape and friends),
// checked glyph for glyph against HarfBuzz itself. It includes Unicode
// normalization against the font's coverage, mark reordering, default
// ignorable handling, fractions, vertical forms, fallback spacing for
// Unicode spaces, fallback mark positioning for fonts without GPOS, and
// script-specific shapers.
//
// All positions are in font units. Shaping is safe for concurrent use;
// the Font caches compiled shaping plans.
//
// # Variable fonts
//
// To shape an instance of a variable font, pass the instance to NewFont:
// NewFont(sf.Instance(map[string]float64{"wght": 700})). One Font
// serves one instance. Advances then come from HVAR (or the gvar phantom
// points), GPOS values and anchors get the deltas of their VariationIndex
// tables from GDEF's item variation store, glyph extents come from the
// varied outlines, and GSUB and GPOS FeatureVariations (such as rvrn)
// swap in the feature tables chosen by their conditions. Results match
// HarfBuzz's. Not covered: vertical metrics (VVAR, and the vertical
// phantom points), and the draft FeatureVariations 1.1 lookup records.
//
// Portions are derived from HarfBuzz (https://github.com/harfbuzz/harfbuzz),
// under its MIT ("Old MIT") license:
//
//	Permission is hereby granted, without written agreement and without
//	license or royalty fees, to use, copy, modify, and distribute this
//	software and its documentation for any purpose, provided that the
//	above copyright notice and the following two paragraphs appear in
//	all copies of this software.
//
//	IN NO EVENT SHALL THE COPYRIGHT HOLDER BE LIABLE TO ANY PARTY FOR
//	DIRECT, INDIRECT, SPECIAL, INCIDENTAL, OR CONSEQUENTIAL DAMAGES
//	ARISING OUT OF THE USE OF THIS SOFTWARE AND ITS DOCUMENTATION, EVEN
//	IF THE COPYRIGHT HOLDER HAS BEEN ADVISED OF THE POSSIBILITY OF SUCH
//	DAMAGE.
//
//	THE COPYRIGHT HOLDER SPECIFICALLY DISCLAIMS ANY WARRANTIES, INCLUDING,
//	BUT NOT LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND
//	FITNESS FOR A PARTICULAR PURPOSE.  THE SOFTWARE PROVIDED HEREUNDER IS
//	ON AN "AS IS" BASIS, AND THE COPYRIGHT HOLDER HAS NO OBLIGATION TO
//	PROVIDE MAINTENANCE, SUPPORT, UPDATES, ENHANCEMENTS, OR MODIFICATIONS.
//
// The full copyright notices are in the NOTICE file at the repository
// root; keep it with binaries that include this package.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except for what a symbol's documentation
// marks experimental.
package shape

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// Feature turns an OpenType feature on or off, for the whole text or a
// range of clusters.
type Feature struct {
	Tag   string // four-letter OpenType tag, such as "liga" or "smcp"
	Value uint32 // 0 turns it off, 1 on; larger values pick alternates
	// Start and End select the clusters [Start, End) the feature applies
	// to. End <= 0 means through the end of the text; both zero means the
	// whole text.
	Start, End int
}

func (f Feature) global() bool { return f.Start <= 0 && f.End <= 0 }

// ParseFeature parses a feature in HarfBuzz's syntax: "kern", "+kern",
// "-kern", "kern=0", "aalt=2", "kern[3:5]", "kern[3]", "kern[:5]=0",
// "kern[3:]".
func ParseFeature(s string) (Feature, error) {
	bad := errors.New("shape: bad feature " + strconv.Quote(s))
	f := Feature{Value: 1}
	s = strings.TrimSpace(s)
	if s == "" {
		return f, bad
	}
	switch s[0] {
	case '-':
		f.Value = 0
		s = s[1:]
	case '+':
		s = s[1:]
	}
	q := byte(0)
	if s != "" && (s[0] == '"' || s[0] == '\'') {
		q = s[0]
		s = s[1:]
	}
	n := 0
	for n < len(s) && n < 4 && (isAlnum(s[n]) || s[n] == ' ' || s[n] == '_') {
		n++
	}
	if n == 0 {
		return f, bad
	}
	f.Tag = (s[:n] + "    ")[:4]
	s = s[n:]
	if q != 0 {
		if s == "" || s[0] != q {
			return f, bad
		}
		s = s[1:]
	}
	if s != "" && s[0] == '[' {
		end := strings.IndexByte(s, ']')
		if end < 0 {
			return f, bad
		}
		r := s[1:end]
		s = s[end+1:]
		if a, b, ok := strings.Cut(r, ":"); ok {
			if a != "" {
				v, err := strconv.Atoi(a)
				if err != nil {
					return f, bad
				}
				f.Start = v
			}
			if b != "" {
				v, err := strconv.Atoi(b)
				if err != nil {
					return f, bad
				}
				f.End = v
			}
		} else if r != "" {
			v, err := strconv.Atoi(r)
			if err != nil {
				return f, bad
			}
			f.Start, f.End = v, v+1
		}
	}
	if s != "" {
		if s[0] != '=' {
			return f, bad
		}
		s = s[1:]
		switch s {
		case "on", "true":
			f.Value = 1
		case "off", "false":
			f.Value = 0
		default:
			v, err := strconv.ParseUint(s, 10, 32)
			if err != nil {
				return f, bad
			}
			f.Value = uint32(v)
		}
	}
	return f, nil
}

// Options control shaping. The zero value guesses script and direction
// from the text and uses the font's default features.
type Options struct {
	Direction Direction // 0: from the script
	Script    string    // ISO 15924 code such as "Latn" or "Arab"; empty guesses from the text
	Language  string    // BCP 47 tag such as "tr" or "sr-Latn"; empty for the default
	Features  []Feature

	// ClusterLevel is one of the Cluster* constants.
	ClusterLevel int

	// BeginningOfText and EndOfText say that the text is not cut out of
	// something longer, which lets a leading mark get a dotted circle.
	BeginningOfText, EndOfText bool

	// PreContext and PostContext are the characters around the text,
	// used for contextual decisions such as Arabic joining.
	PreContext, PostContext []rune

	PreserveDefaultIgnorables bool // show default ignorables (ZWJ, VS) as glyphs
	RemoveDefaultIgnorables   bool // drop them instead of using the space glyph
	NoDottedCircle            bool // never insert U+25CC before a lone mark

	// Invisible is the glyph for hidden default ignorables; 0 uses the
	// font's space.
	Invisible sfnt.GlyphID
	// NotFound is the glyph for characters the font lacks.
	NotFound sfnt.GlyphID
	// NotFoundVS, when UseNotFoundVS is set, replaces variation selectors
	// that the font does not support.
	NotFoundVS    sfnt.GlyphID
	UseNotFoundVS bool

	// WorkLeft, when not nil, bounds the work of several calls together,
	// for text set in fonts that cannot be trusted: a font can make every
	// call, however short its text, cost some 20 ms and grow to 65,536
	// glyphs. Each call takes what it uses from *WorkLeft (about one per
	// rule tried and per glyph returned, and for a font far larger than
	// real ones what it lists to plan the shaping) and stops applying the
	// font's rules once that runs out, as it does at its own limit; the
	// text is still returned as glyphs. Glyphs past four per character of
	// the call's text, more than real fonts make on average, take 64 each,
	// so that all calls together return at most four glyphs per character
	// and one more per 64 of *WorkLeft, or little over. Ordinary text takes
	// up to a few hundred per character. Calls that share a WorkLeft must
	// not run at the same time.
	//
	// Experimental: a counter that Shape writes to, for image/svg; it may
	// become another kind of limit.
	WorkLeft *int
}

// Glyph is one positioned glyph of the output, in visual order.
type Glyph struct {
	// ID is the glyph. As in HarfBuzz, a malformed font's substitutions
	// can name a glyph past its NumGlyphs; that glyph has no advance, and
	// sfnt.Font.LoadGlyph reports sfnt.ErrNoGlyph for it.
	ID sfnt.GlyphID
	// Cluster is the index of the first input character (Shape) or byte
	// (ShapeString) that the glyph belongs to.
	Cluster int
	// Advances and offsets in font units; y grows upward.
	XAdvance, YAdvance int32
	XOffset, YOffset   int32
}

const (
	maxLenFactor = 512
	maxLenMin    = 65536
	maxOpsFactor = 65536
	maxOpsMin    = 524288
	maxOpsMax    = 0x1FFFFFFF
)

// What growth costs a caller that sets Options.WorkLeft: freeGrowth glyphs
// per character cost no more than the rules that make them, and each one
// past that growthWork, for the memory that it takes here and in the
// caller. Of the fonts tried, Noto Nastaliq Urdu makes the most of running
// text, 1.5 glyphs per character; single characters can have more.
const (
	freeGrowth = 4
	growthWork = 64
)

// Shape shapes text. Glyph clusters are indices into text.
func Shape(f *Font, text []rune, opt *Options) []Glyph {
	b := getBuffer()
	info := b.info[:0]
	for i, r := range text {
		if r < 0 || r > 0x10FFFF || (r >= 0xD800 && r <= 0xDFFF) {
			r = 0xFFFD
		}
		info = append(info, glyphInfo{cp: uint32(r), cluster: i})
	}
	return shapeInfo(f, b, info, opt)
}

// ShapeString shapes UTF-8 text. Glyph clusters are byte offsets into s;
// invalid bytes shape as U+FFFD.
func ShapeString(f *Font, s string, opt *Options) []Glyph {
	b := getBuffer()
	info := b.info[:0]
	for i, r := range s {
		info = append(info, glyphInfo{cp: uint32(r), cluster: i})
	}
	return shapeInfo(f, b, info, opt)
}

// bufferPool keeps shaping buffers between calls: their glyph arrays are
// the main allocation of a shaping call.
var bufferPool sync.Pool

func getBuffer() *buffer {
	if b, ok := bufferPool.Get().(*buffer); ok {
		return b
	}
	return &buffer{}
}

// maxPooledGlyphs keeps a single huge paragraph from pinning its buffers.
const maxPooledGlyphs = 1 << 14

func putBuffer(b *buffer) {
	if cap(b.info) > maxPooledGlyphs || cap(b.out) > maxPooledGlyphs || cap(b.pos) > maxPooledGlyphs {
		return
	}
	*b = buffer{info: b.info[:0], out: b.out[:0], pos: b.pos[:0], posBufs: b.posBufs}
	bufferPool.Put(b)
}

func shapeInfo(f *Font, b *buffer, info []glyphInfo, opt *Options) (out []Glyph) {
	defer putBuffer(b)
	if opt == nil {
		opt = &Options{}
	}
	props := segmentProps{dir: opt.Direction, script: normalizeScript(opt.Script), language: normalizeLanguage(opt.Language)}
	if props.script == "" {
		for i := range info {
			if s := scriptOf(rune(info[i].cp)); s != "Zyyy" && s != "Zinh" && s != "Zzzz" {
				props.script = s
				break
			}
		}
	}
	if !props.dir.valid() {
		props.dir = horizontalDirection(props.script)
		if !props.dir.valid() {
			props.dir = LTR
		}
	}
	n := len(info)
	maxLen := max(n*maxLenFactor, maxLenMin)
	maxOps := int(min(max(int64(n)*maxOpsFactor, maxOpsMin), maxOpsMax))
	spare, planCost := math.MaxInt, 0
	if opt.WorkLeft != nil {
		left := max(*opt.WorkLeft, 0)
		spare = left
		maxOps = min(maxOps, left)
		// HarfBuzz's own limit on growth: enough for real fonts.
		maxLen = min(maxLen, n+min(left, maxLen), max(n*64, 16384), n*freeGrowth+left/growthWork)
		defer func() {
			// A buffer that grew too far was filled too, although its
			// glyphs are dropped.
			glyphs := max(len(out), n, b.overLen)
			extra := int64(max(glyphs-n*freeGrowth, 0)) * (growthWork - 1)
			used := maxOps - max(b.maxOps, 0) + glyphs + planCost
			*opt.WorkLeft = left - int(min(int64(left), int64(used)+extra))
		}()
	}
	*b = buffer{
		info: info, out: b.out[:0], pos: b.pos[:0], posBufs: b.posBufs, dir: props.dir, script: props.script, clusterLevel: opt.ClusterLevel,
		bot: opt.BeginningOfText, eot: opt.EndOfText,
		preserveDI: opt.PreserveDefaultIgnorables, removeDI: opt.RemoveDefaultIgnorables,
		noDotted: opt.NoDottedCircle, invisible: uint32(opt.Invisible), notFound: uint32(opt.NotFound),
		notFoundVS: -1, successful: true, randomState: 1,
		maxLen: maxLen,
		maxOps: maxOps,
	}
	if opt.UseNotFoundVS {
		b.notFoundVS = int64(opt.NotFoundVS)
	}
	b.context[0] = reverseRunes(opt.PreContext)
	b.context[1] = opt.PostContext
	if n == 0 {
		return nil
	}
	p, cost := f.planFor(props, opt.Features, spare)
	planCost = cost
	c := &shapeCtx{plan: p, font: f, b: b, user: opt.Features}
	c.shape()
	out = make([]Glyph, len(b.info))
	for i := range b.info {
		gi, gp := &b.info[i], &b.pos[i]
		out[i] = Glyph{ID: sfnt.GlyphID(gi.cp), Cluster: gi.cluster,
			XAdvance: gp.xAdv, YAdvance: gp.yAdv, XOffset: gp.xOff, YOffset: gp.yOff}
	}
	return out
}

// reverseRunes returns the pre-context nearest character first, as
// HarfBuzz stores it.
func reverseRunes(r []rune) []rune {
	if len(r) == 0 {
		return nil
	}
	out := make([]rune, 0, min(len(r), 5))
	for i := len(r) - 1; i >= 0 && len(out) < 5; i-- {
		out = append(out, r[i])
	}
	return out
}
