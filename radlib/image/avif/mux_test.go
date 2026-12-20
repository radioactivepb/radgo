package avif

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/av1"
)

// A small AVIF writer for tests: it wraps AV1 streams from
// video/av1/testdata in HEIF items or tracks with chosen properties.

func mkBox(typ string, parts ...[]byte) []byte {
	n := 8
	for _, p := range parts {
		n += len(p)
	}
	b := make([]byte, 8, n)
	binary.BigEndian.PutUint32(b, uint32(n))
	copy(b[4:], typ)
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}

func fullBox(typ string, v uint8, flags uint32, parts ...[]byte) []byte {
	h := []byte{v, byte(flags >> 16), byte(flags >> 8), byte(flags)}
	return mkBox(typ, append([][]byte{h}, parts...)...)
}

func be16(v int) []byte { return []byte{byte(v >> 8), byte(v)} }
func be32(v int) []byte { return []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)} }

func cat(parts ...[]byte) []byte {
	var b []byte
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}

type obu struct {
	typ  int
	data []byte // whole OBU
	body []byte
}

// splitOBUs splits a low-overhead bitstream into OBUs.
func splitOBUs(b []byte) []obu {
	var out []obu
	for len(b) > 0 {
		h := b[0]
		typ := int(h>>3) & 15
		ext := h>>2&1 != 0
		n := 1
		if ext {
			n++
		}
		size, k := 0, 0
		for i := 0; i < 8; i++ {
			c := b[n+k]
			size |= int(c&127) << (7 * i)
			k++
			if c < 128 {
				break
			}
		}
		end := n + k + size
		out = append(out, obu{typ, b[:end], b[n+k : end]})
		b = b[end:]
	}
	return out
}

// temporalUnits splits a stream at its temporal delimiters, dropping them.
func temporalUnits(b []byte) [][]byte {
	var tus [][]byte
	var cur []byte
	for _, o := range splitOBUs(b) {
		if o.typ == 2 {
			if cur != nil {
				tus = append(tus, cur)
			}
			cur = []byte{}
			continue
		}
		cur = append(cur, o.data...)
	}
	if len(cur) > 0 {
		tus = append(tus, cur)
	}
	return tus
}

type streamInfo struct {
	seq  *av1.SequenceHeader
	w, h int
}

func probe(t testing.TB, b []byte) streamInfo {
	var si streamInfo
	for _, o := range splitOBUs(b) {
		if o.typ == 1 {
			s, err := av1.ParseSequenceHeader(o.body)
			if err != nil {
				t.Fatal(err)
			}
			si.seq = s
			break
		}
	}
	fs, err := (&av1.Decoder{}).Decode(temporalUnits(b)[0])
	if err != nil || len(fs) == 0 {
		t.Fatalf("probe: %v", err)
	}
	si.w, si.h = fs[len(fs)-1].Width, fs[len(fs)-1].Height
	return si
}

func av1CBox(s *av1.SequenceHeader) []byte {
	hb, tw := 0, 0
	if s.BitDepth > 8 {
		hb = 1
	}
	if s.BitDepth == 12 {
		tw = 1
	}
	mono := 0
	if s.Monochrome {
		mono = 1
	}
	b2 := byte(hb<<6 | tw<<5 | mono<<4 | s.SubsamplingX<<3 | s.SubsamplingY<<2 | s.ChromaSamplePosition)
	return mkBox("av1C", []byte{0x81, byte(s.Profile << 5), b2, 0})
}

func ispeBox(w, h int) []byte { return fullBox("ispe", 0, 0, be32(w), be32(h)) }

func pixiBox(depth, n int) []byte {
	b := []byte{byte(n)}
	for i := 0; i < n; i++ {
		b = append(b, byte(depth))
	}
	return fullBox("pixi", 0, 0, b)
}

func nclxBox(cp, tc, mc int, full bool) []byte {
	f := byte(0)
	if full {
		f = 0x80
	}
	return mkBox("colr", []byte("nclx"), be16(cp), be16(tc), be16(mc), []byte{f})
}

func auxCBox(urn string) []byte { return fullBox("auxC", 0, 0, []byte(urn), []byte{0}) }

type mprop struct {
	box       []byte
	essential bool
}

type mitem struct {
	id          int
	typ         string
	data        []byte
	props       []mprop
	refs        map[string][]int
	contentType string
}

// muxStill writes an AVIF file with the given items, primary first.
func muxStill(primary int, items []mitem) []byte {
	ftyp := mkBox("ftyp", []byte("avif"), be32(0), []byte("avifmif1miaf"))
	hdlr := fullBox("hdlr", 0, 0, be32(0), []byte("pict"), make([]byte, 12), []byte{0})
	pitm := fullBox("pitm", 0, 0, be16(primary))
	var infes [][]byte
	for _, it := range items {
		b := cat(be16(it.id), be16(0), []byte(it.typ), []byte{0})
		if it.typ == "mime" {
			b = cat(b, []byte(it.contentType), []byte{0})
		}
		infes = append(infes, fullBox("infe", 2, 0, b))
	}
	iinf := fullBox("iinf", 0, 0, cat(append([][]byte{be16(len(items))}, infes...)...))
	var refs [][]byte
	for _, it := range items {
		var types []string
		for k := range it.refs {
			types = append(types, k)
		}
		sort.Strings(types)
		for _, k := range types {
			to := it.refs[k]
			b := cat(be16(it.id), be16(len(to)))
			for _, x := range to {
				b = cat(b, be16(x))
			}
			refs = append(refs, mkBox(k, b))
		}
	}
	var iref []byte
	if len(refs) > 0 {
		iref = fullBox("iref", 0, 0, cat(refs...))
	}
	var ipco [][]byte
	var ipma []byte
	for _, it := range items {
		ipma = cat(ipma, be16(it.id), []byte{byte(len(it.props))})
		for _, p := range it.props {
			ipco = append(ipco, p.box)
			e := byte(0)
			if p.essential {
				e = 0x80
			}
			ipma = append(ipma, e|byte(len(ipco)))
		}
	}
	iprp := mkBox("iprp", mkBox("ipco", ipco...), fullBox("ipma", 0, 0, be32(len(items)), ipma))
	// iloc with 4-byte offsets and lengths; offsets are patched once the
	// meta size is known.
	ilocFor := func(base int) []byte {
		b := cat([]byte{0x44, 0x00}, be16(len(items)))
		off := base
		for _, it := range items {
			b = cat(b, be16(it.id), be16(0), be16(1), be32(off), be32(len(it.data)))
			off += len(it.data)
		}
		return fullBox("iloc", 0, 0, b)
	}
	build := func(base int) []byte {
		return fullBox("meta", 0, 0, hdlr, pitm, ilocFor(base), iinf, iref, iprp)
	}
	m := build(0)
	base := len(ftyp) + len(m) + 8
	m = build(base)
	var payload []byte
	for _, it := range items {
		payload = append(payload, it.data...)
	}
	return cat(ftyp, m, mkBox("mdat", payload))
}

// muxSequence writes an image sequence with a colour track and an
// optional alpha track. loops < 0 omits the edit list.
func muxSequence(color, alpha [][]byte, cs, as *av1.SequenceHeader, w, h int, deltas []int, timescale int, loops int, prem bool) []byte {
	ftyp := mkBox("ftyp", []byte("avis"), be32(0), []byte("avismsf1iso8mif1miafMA1A"))
	var mdat []byte
	trak := func(id int, samples [][]byte, seq *av1.SequenceHeader, base int, auxl bool) []byte {
		total := 0
		for _, d := range deltas {
			total += d
		}
		dur := total
		switch {
		case loops > 0:
			dur = total * loops
		case loops == 0:
			dur = -1 // indefinite
		}
		tkhd := fullBox("tkhd", 0, 1, be32(0), be32(0), be32(id), be32(0), be32(dur), make([]byte, 52), be32(w<<16), be32(h<<16))
		mdhd := fullBox("mdhd", 0, 0, be32(0), be32(0), be32(timescale), be32(total), be32(0))
		hdlr := fullBox("hdlr", 0, 0, be32(0), []byte("pict"), make([]byte, 12), []byte{0})
		entry := cat(make([]byte, 6), be16(1), make([]byte, 16), be16(w), be16(h), be32(0x480000), be32(0x480000), be32(0), be16(1), make([]byte, 32), be16(24), []byte{0xff, 0xff})
		entry = cat(entry, av1CBox(seq), pixiBox(seq.BitDepth, 3))
		if auxl {
			entry = cat(entry, fullBox("auxi", 0, 0, []byte("urn:mpeg:mpegB:cicp:systems:auxiliary:alpha\x00")))
		}
		stsd := fullBox("stsd", 0, 0, be32(1), mkBox("av01", entry))
		var stts []byte
		for _, d := range deltas {
			stts = cat(stts, be32(1), be32(d))
		}
		stts = fullBox("stts", 0, 0, be32(len(deltas)), stts)
		stsc := fullBox("stsc", 0, 0, be32(1), be32(1), be32(len(samples)), be32(1))
		var sz []byte
		for _, s := range samples {
			sz = cat(sz, be32(len(s)))
		}
		stsz := fullBox("stsz", 0, 0, be32(0), be32(len(samples)), sz)
		stco := fullBox("stco", 0, 0, be32(1), be32(base))
		stbl := mkBox("stbl", stsd, stts, stsc, stsz, stco)
		minf := mkBox("minf", stbl)
		var parts [][]byte
		parts = append(parts, tkhd)
		if loops >= 0 {
			parts = append(parts, mkBox("edts", fullBox("elst", 0, 1, be32(1), be32(total), be32(0), be16(1), be16(0))))
		}
		if auxl {
			parts = append(parts, mkBox("tref", mkBox("auxl", be32(1))))
		} else if prem && alpha != nil {
			parts = append(parts, mkBox("tref", mkBox("prem", be32(2))))
		}
		parts = append(parts, mkBox("mdia", mdhd, hdlr, minf))
		return mkBox("trak", parts...)
	}
	build := func(base int) []byte {
		mvhd := fullBox("mvhd", 0, 0, make([]byte, 8), be32(timescale), be32(0), make([]byte, 80))
		n := 0
		for _, s := range color {
			n += len(s)
		}
		parts := [][]byte{mvhd, trak(1, color, cs, base, false)}
		if alpha != nil {
			parts = append(parts, trak(2, alpha, as, base+n, true))
		}
		return mkBox("moov", parts...)
	}
	m := build(0)
	base := len(ftyp) + len(m) + 8
	m = build(base)
	for _, s := range color {
		mdat = append(mdat, s...)
	}
	for _, s := range alpha {
		mdat = append(mdat, s...)
	}
	return cat(ftyp, m, mkBox("mdat", mdat))
}

const av1Testdata = "../../video/av1/testdata"

func readStream(t testing.TB, name string) []byte {
	b, err := os.ReadFile(filepath.Join(av1Testdata, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// synthFile is one generated test file.
type synthFile struct {
	name string
	data []byte
}

// synthFiles builds AVIF files covering colour conversion cases from the
// AV1 test streams.
func synthFiles(t testing.TB) []synthFile {
	var out []synthFile
	stills := []string{"still-aom", "still-aom12", "still-aom444m", "still-aomodd", "still-ll", "still-ll10", "still-ll422", "still-llgray", "still-rav1e"}
	for _, name := range stills {
		b := readStream(t, name+".obu")
		si := probe(t, b)
		s := si.seq
		data := temporalUnits(b)[0]
		nch := 3
		if s.Monochrome {
			nch = 1
		}
		base := []mprop{{ispeBox(si.w, si.h), false}, {av1CBox(s), true}, {pixiBox(s.BitDepth, nch), false}}
		still := func(suffix string, extra []mprop, alpha bool, prem bool) {
			color := mitem{id: 1, typ: "av01", data: data, props: append(append([]mprop{}, base...), extra...)}
			items := []mitem{color}
			if alpha {
				a := mitem{id: 2, typ: "av01", data: data, props: []mprop{{ispeBox(si.w, si.h), false}, {av1CBox(s), true}, {pixiBox(s.BitDepth, 1), false}, {auxCBox("urn:mpeg:mpegB:cicp:systems:auxiliary:alpha"), false}},
					refs: map[string][]int{"auxl": {1}}}
				items = append(items, a)
				if prem {
					items[0].refs = map[string][]int{"prem": {2}}
				}
			}
			out = append(out, synthFile{fmt.Sprintf("%s-%s.avif", name, suffix), muxStill(1, items)})
		}
		still("plain", nil, false, false)
		still("alpha", nil, true, false)
		still("prem", nil, true, true)
		still("709full", []mprop{{nclxBox(1, 13, 1, true), false}}, false, false)
		still("2020lim", []mprop{{nclxBox(9, 16, 9, false), false}}, false, false)
		still("fcc", []mprop{{nclxBox(1, 13, 4, false), false}}, false, false)
		still("240", []mprop{{nclxBox(7, 7, 7, true), false}}, false, false)
		still("cdncl9", []mprop{{nclxBox(9, 13, 12, false), false}}, false, false)
		still("cdncl12", []mprop{{nclxBox(12, 13, 12, true), false}}, false, false)
		still("cdnclX", []mprop{{nclxBox(99, 13, 12, true), false}}, false, false)
		still("mc15", []mprop{{nclxBox(1, 13, 15, true), false}}, false, false)
		if !s.Monochrome && s.SubsamplingX == 0 {
			still("identity", []mprop{{nclxBox(1, 13, 0, true), false}}, false, false)
			still("identitylim", []mprop{{nclxBox(1, 13, 0, false), false}}, true, true)
		}
		still("ycgco", []mprop{{nclxBox(1, 13, 8, true), false}}, true, true)
		still("ycgcolim", []mprop{{nclxBox(1, 13, 8, false), false}}, false, false)
		still("bt2020cl", []mprop{{nclxBox(9, 13, 10, false), false}}, false, false)
	}

	// Image sequences from the inter test clips; alpha from the same
	// stream.
	for _, name := range []string{"clip-aom10i", "clip-aom422i", "clip-aomgray", "clip-svt"} {
		b := readStream(t, name+".obu")
		si := probe(t, b)
		tus := temporalUnits(b)
		deltas := make([]int, len(tus))
		for i := range deltas {
			deltas[i] = 100 + 10*i
		}
		out = append(out, synthFile{name + "-seq.avif", muxSequence(tus, nil, si.seq, nil, si.w, si.h, deltas, 1000, 3, false)})
		out = append(out, synthFile{name + "-seqalpha.avif", muxSequence(tus, tus, si.seq, si.seq, si.w, si.h, deltas, 1000, 0, true)})
		out = append(out, synthFile{name + "-seqnoedts.avif", muxSequence(tus, nil, si.seq, nil, si.w, si.h, deltas, 600, -1, false)})
	}
	return out
}

func TestSynthReference(t *testing.T) {
	ref := os.Getenv("RADLIB_AVIF_REF")
	if ref == "" {
		t.Skip("RADLIB_AVIF_REF not set")
	}
	dir := t.TempDir()
	for _, f := range synthFiles(t) {
		p := filepath.Join(dir, f.name)
		if err := os.WriteFile(p, f.data, 0o644); err != nil {
			t.Fatal(err)
		}
		if os.Getenv("RADLIB_AVIF_KEEP") != "" {
			os.WriteFile(filepath.Join(os.Getenv("RADLIB_AVIF_KEEP"), f.name), f.data, 0o644)
		}
		compareWithRef(t, ref, p, dir)
	}
}
