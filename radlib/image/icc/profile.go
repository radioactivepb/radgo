// Package icc reads ICC colour profiles (versions 2 and 4) and converts
// colours between them.
//
// Profile reading, pipeline construction, rendering intents, black point
// detection and black point compensation are a port of LittleCMS 2
// (Copyright (c) 1998-2024 Marti Maria Saguer, MIT licence), so
// conversions agree with LittleCMS, the colour engine used by GIMP,
// Firefox's fallback paths, Pillow and most Linux software.
//
// Matrix/TRC, LUT-based (lut8, lut16, lutAtoB, lutBtoA) and floating-point
// (DToBx/BToDx multi-processing element) profiles of any device colour
// space are supported, with XYZ or Lab connection spaces. Named-colour and
// ICC v5 profiles are not.
//
// # Quick start
//
//	src, err := icc.Parse(profile)
//	if err != nil {
//		return err
//	}
//	t, err := icc.NewTransform(src, icc.SRGB(), icc.Perceptual, 0)
//	if err != nil {
//		return err
//	}
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package icc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf16"

	"git.radon.win/radon/radlib-go/v2/internal/errs"
)

// Signature is a four-byte ICC signature such as 'RGB ' or 'mntr'.
type Signature uint32

// String returns the Signature as readable text.
func (s Signature) String() string {
	b := [4]byte{byte(s >> 24), byte(s >> 16), byte(s >> 8), byte(s)}
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			return fmt.Sprintf("0x%08x", uint32(s))
		}
	}
	return string(b[:])
}

func sig(s string) Signature {
	return Signature(uint32(s[0])<<24 | uint32(s[1])<<16 | uint32(s[2])<<8 | uint32(s[3]))
}

// Profile classes.
var (
	ClassInput      = sig("scnr")
	ClassDisplay    = sig("mntr")
	ClassOutput     = sig("prtr")
	ClassLink       = sig("link")
	ClassAbstract   = sig("abst")
	ClassColorSpace = sig("spac")
	ClassNamedColor = sig("nmcl")
)

// Colour spaces.
var (
	SpaceXYZ  = sig("XYZ ")
	SpaceLab  = sig("Lab ")
	SpaceRGB  = sig("RGB ")
	SpaceGray = sig("GRAY")
	SpaceCMYK = sig("CMYK")
	SpaceCMY  = sig("CMY ")
)

// Channels returns the number of channels of a colour space signature, or
// 0 if it is unknown.
func Channels(s Signature) int {
	switch s {
	case sig("GRAY"), sig("MCH1"), sig("1CLR"):
		return 1
	case sig("MCH2"), sig("2CLR"):
		return 2
	case sig("XYZ "), sig("Lab "), sig("Luv "), sig("YCbr"), sig("Yxy "), sig("RGB "),
		sig("HSV "), sig("HLS "), sig("CMY "), sig("MCH3"), sig("3CLR"), sig("LuvK"):
		return 3
	case sig("CMYK"), sig("MCH4"), sig("4CLR"):
		return 4
	case sig("MCH5"), sig("5CLR"):
		return 5
	case sig("MCH6"), sig("6CLR"):
		return 6
	case sig("MCH7"), sig("7CLR"):
		return 7
	case sig("MCH8"), sig("8CLR"):
		return 8
	case sig("MCH9"), sig("9CLR"):
		return 9
	case sig("MCHA"), sig("ACLR"):
		return 10
	case sig("MCHB"), sig("BCLR"):
		return 11
	case sig("MCHC"), sig("CCLR"):
		return 12
	case sig("MCHD"), sig("DCLR"):
		return 13
	case sig("MCHE"), sig("ECLR"):
		return 14
	case sig("MCHF"), sig("FCLR"):
		return 15
	}
	return 0
}

// Intent is an ICC rendering intent.
type Intent uint32

// The four ICC rendering intents.
const (
	Perceptual           Intent = 0
	RelativeColorimetric Intent = 1
	Saturation           Intent = 2
	AbsoluteColorimetric Intent = 3
)

// String returns the Intent as readable text.
func (i Intent) String() string {
	switch i {
	case Perceptual:
		return "perceptual"
	case RelativeColorimetric:
		return "relative colorimetric"
	case Saturation:
		return "saturation"
	case AbsoluteColorimetric:
		return "absolute colorimetric"
	}
	return fmt.Sprintf("Intent(%d)", uint32(i))
}

// Errors returned by Parse and NewTransform.
var (
	ErrNotICC      = errors.New("icc: not an ICC profile")
	ErrUnsupported = errs.Unsupported("icc: unsupported profile")
)

// Profile is a parsed ICC profile. It is immutable and safe for concurrent
// use.
type Profile struct {
	// Version is the encoded header version, such as 0x02100000 for 2.1
	// or 0x04300000 for 4.3.
	Version    uint32
	Class      Signature
	ColorSpace Signature // the device side, such as SpaceRGB
	PCS        Signature // the connection space, SpaceXYZ or SpaceLab
	Intent     Intent    // the header's rendering intent
	// Description is the profile description tag ('desc'), in English
	// when the profile has several languages.
	Description string

	tags map[Signature]*tagValue
}

type tagValue struct {
	typ Signature
	val any // xyz, [9]float64, *curve, *pipeline, string
}

// IsMatrixShaper reports whether the profile has a matrix/TRC (or gray
// TRC) model, which LittleCMS uses when no LUT applies.
func (p *Profile) IsMatrixShaper() bool {
	switch p.ColorSpace {
	case SpaceGray:
		return p.has("kTRC")
	case SpaceRGB:
		return p.has("rXYZ") && p.has("gXYZ") && p.has("bXYZ") &&
			p.has("rTRC") && p.has("gTRC") && p.has("bTRC")
	}
	return false
}

func (p *Profile) has(s string) bool { _, ok := p.tags[sig(s)]; return ok }

func (p *Profile) tag(s string) any {
	t := p.tags[sig(s)]
	if t == nil {
		return nil
	}
	return t.val
}

const maxTags = 100

// Parse reads an ICC profile. Tags the conversion code does not use are
// skipped; tags it uses that are malformed make the profile fail later in
// NewTransform, as in LittleCMS, unless Parse can reject them outright.
func Parse(b []byte) (*Profile, error) {
	if len(b) < 132 || string(b[36:40]) != "acsp" {
		return nil, ErrNotICC
	}
	be := binary.BigEndian
	p := &Profile{
		Version:    validatedVersion(be.Uint32(b[8:])),
		Class:      Signature(be.Uint32(b[12:])),
		ColorSpace: Signature(be.Uint32(b[16:])),
		PCS:        Signature(be.Uint32(b[20:])),
		Intent:     Intent(be.Uint32(b[64:])),
		tags:       map[Signature]*tagValue{},
	}
	if p.Version > 0x04400000 {
		return nil, fmt.Errorf("%w: version %#x", ErrUnsupported, p.Version)
	}
	switch p.Class {
	case 0, ClassInput, ClassDisplay, ClassOutput, ClassLink, ClassAbstract,
		ClassColorSpace, ClassNamedColor, sig("cenc"):
	default:
		return nil, fmt.Errorf("%w: device class %v", ErrUnsupported, p.Class)
	}
	size := uint64(be.Uint32(b[0:]))
	if size >= uint64(len(b)) {
		size = uint64(len(b))
	}
	n := be.Uint32(b[128:])
	if n > maxTags {
		return nil, fmt.Errorf("icc: too many tags (%d)", n)
	}
	if uint64(132)+12*uint64(n) > uint64(len(b)) {
		return nil, errors.New("icc: truncated tag directory")
	}
	type entry struct {
		sig       Signature
		off, size uint32
	}
	var dir []entry
	for i := uint32(0); i < n; i++ {
		e := b[132+12*i:]
		t := entry{Signature(be.Uint32(e)), be.Uint32(e[4:]), be.Uint32(e[8:])}
		if t.size == 0 || t.off == 0 {
			continue
		}
		if uint64(t.off)+uint64(t.size) > size {
			continue
		}
		for _, d := range dir {
			if d.sig == t.sig {
				return nil, errors.New("icc: duplicate tag")
			}
		}
		dir = append(dir, t)
	}
	r := reader{b[:size]}
	for _, t := range dir {
		allowed := tagTypes[t.sig]
		if allowed == nil {
			// Present but not read by the conversion code.
			p.tags[t.sig] = &tagValue{}
			continue
		}
		tv := &tagValue{}
		p.tags[t.sig] = tv
		if t.size < 8 {
			continue
		}
		typ := Signature(r.u32(t.off))
		ok := false
		for _, a := range allowed {
			if a == typ {
				ok = true
			}
		}
		if !ok {
			continue
		}
		tv.typ = typ
		v, err := readTag(r, t.sig, typ, t.off, t.size)
		if err == nil {
			tv.val = v
		}
	}
	if s, ok := p.tag("desc").(string); ok {
		p.Description = s
	}
	return p, nil
}

func validatedVersion(v uint32) uint32 {
	major := v >> 24
	if major > 9 {
		major = 9
	}
	hi := (v >> 16) & 0xf0
	lo := (v >> 16) & 0x0f
	if hi > 0x90 {
		hi = 0x90
	}
	if lo > 9 {
		lo = 9
	}
	return major<<24 | (hi|lo)<<16
}

var (
	typXYZ  = sig("XYZ ")
	typCurv = sig("curv")
	typPara = sig("para")
	typSF32 = sig("sf32")
	typMft1 = sig("mft1")
	typMft2 = sig("mft2")
	typMAB  = sig("mAB ")
	typMBA  = sig("mBA ")
	typDesc = sig("desc")
	typMluc = sig("mluc")
	typText = sig("text")
)

// tagTypes lists, for each tag the conversion code reads, the tag types
// LittleCMS accepts for it.
var tagTypes = map[Signature][]Signature{
	sig("wtpt"): {typXYZ},
	sig("bkpt"): {typXYZ},
	sig("rXYZ"): {typXYZ},
	sig("gXYZ"): {typXYZ},
	sig("bXYZ"): {typXYZ},
	sig("rTRC"): {typCurv, typPara},
	sig("gTRC"): {typCurv, typPara},
	sig("bTRC"): {typCurv, typPara},
	sig("kTRC"): {typCurv, typPara},
	sig("chad"): {typSF32},
	sig("A2B0"): {typMft2, typMAB, typMft1},
	sig("A2B1"): {typMft2, typMAB, typMft1},
	sig("A2B2"): {typMft2, typMAB, typMft1},
	sig("D2B0"): {typMPE},
	sig("D2B1"): {typMPE},
	sig("D2B2"): {typMPE},
	sig("D2B3"): {typMPE},
	sig("B2D0"): {typMPE},
	sig("B2D1"): {typMPE},
	sig("B2D2"): {typMPE},
	sig("B2D3"): {typMPE},
	sig("B2A0"): {typMft2, typMBA, typMft1},
	sig("B2A1"): {typMft2, typMBA, typMft1},
	sig("B2A2"): {typMft2, typMBA, typMft1},
	sig("desc"): {typDesc, typMluc, typText},
}

type xyz struct{ X, Y, Z float64 }

// reader reads big-endian values; out-of-range reads return ok=false
// through the checked helpers.
type reader struct{ b []byte }

func (r reader) in(off, n uint64) bool { return off+n <= uint64(len(r.b)) && off+n >= off }

func (r reader) u32(off uint32) uint32 {
	if !r.in(uint64(off), 4) {
		return 0
	}
	return binary.BigEndian.Uint32(r.b[off:])
}

func s15(v uint32) float64 { return float64(int32(v)) / 65536 }

func readTag(r reader, tagSig, typ Signature, off, size uint32) (any, error) {
	body := uint64(off) + 8
	switch typ {
	case typXYZ:
		if !r.in(body, 12) {
			return nil, errShort
		}
		return xyz{s15(r.u32(uint32(body))), s15(r.u32(uint32(body + 4))), s15(r.u32(uint32(body + 8)))}, nil
	case typSF32:
		if uint64(size) < 8+36 || !r.in(body, 36) {
			return nil, errShort
		}
		var m [9]float64
		for i := range m {
			m[i] = s15(r.u32(uint32(body) + 4*uint32(i)))
		}
		return m, nil
	case typCurv:
		c, _, err := readCurv(r, body)
		return c, err
	case typPara:
		c, _, err := readPara(r, body)
		return c, err
	case typMft1:
		return readLut8(r, body)
	case typMft2:
		return readLut16(r, body)
	case typMAB:
		return readLutAtoB(r, uint64(off))
	case typMBA:
		return readLutBtoA(r, uint64(off))
	case typMPE:
		return readMPE(r, uint64(off))
	case typDesc, typText:
		return readText(r, typ, body, uint64(size)-8)
	case typMluc:
		return readMluc(r, uint64(off), uint64(size))
	}
	return nil, ErrUnsupported
}

var errShort = errors.New("icc: truncated tag")

func readText(r reader, typ Signature, body, n uint64) (string, error) {
	if typ == typDesc {
		if !r.in(body, 4) {
			return "", errShort
		}
		cnt := uint64(r.u32(uint32(body)))
		body += 4
		if cnt > n-4 {
			cnt = n - 4
		}
		n = cnt
	}
	if !r.in(body, n) {
		return "", errShort
	}
	s := r.b[body : body+n]
	for i, c := range s {
		if c == 0 {
			s = s[:i]
			break
		}
	}
	return string(s), nil
}

func readMluc(r reader, off, size uint64) (string, error) {
	if !r.in(off, 16) {
		return "", errShort
	}
	n := uint64(r.u32(uint32(off + 8)))
	recSize := uint64(r.u32(uint32(off + 12)))
	if n == 0 || recSize < 12 || n > uint64(len(r.b)) || recSize > uint64(len(r.b)) ||
		!r.in(off+16, n*recSize) {
		return "", errShort
	}
	best, bestScore := uint64(0), 0
	for i := uint64(0); i < n; i++ {
		rec := off + 16 + i*recSize
		score := 1
		if string(r.b[rec:rec+2]) == "en" {
			score = 2
			if string(r.b[rec+2:rec+4]) == "US" {
				score = 3
			}
		}
		if score > bestScore {
			best, bestScore = rec, score
		}
	}
	l := uint64(r.u32(uint32(best + 4)))
	o := uint64(r.u32(uint32(best + 8)))
	if o+l > size || !r.in(off+o, l) {
		return "", errShort
	}
	u := make([]uint16, l/2)
	for j := range u {
		u[j] = binary.BigEndian.Uint16(r.b[off+o+2*uint64(j):])
	}
	return string(utf16.Decode(u)), nil
}
