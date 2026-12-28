package vp9

import (
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

type bitWriter struct {
	b []byte
	n int
}

func (w *bitWriter) f(n int, v uint32) {
	for i := n - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[len(w.b)-1] |= byte(v>>i&1) << (7 - w.n%8)
		w.n++
	}
}

func (w *bitWriter) flag(v bool) {
	if v {
		w.f(1, 1)
	} else {
		w.f(1, 0)
	}
}

// synth writes random, valid VP9 streams, to reach the syntax that encoders
// seldom use. It keeps only what the syntax depends on.
type synth struct {
	r       *rand.Rand
	profile uint32
	depth   uint32
	subX    uint32
	subY    uint32
	sizes   [][2]int
	refs    [numRefFrames]struct {
		size   [2]int
		filled bool
		id     int // which picture, for the check of the slots
	}
	pictures int
}

// frameInfo is what the generator knows of a frame it wrote.
type frameInfo struct {
	id        int    // of the picture decoded, or shown
	before    [8]int // ids behind the reference indices before the frame
	existing  bool
	shown     bool
	refsNamed [3]int // ids of LAST, GOLDEN, ALTREF
	inter     bool
}

func (s *synth) pick(n int) uint32 { return uint32(s.r.IntN(n)) }
func (s *synth) chance(n int) bool { return s.r.IntN(n) == 0 }
func (s *synth) signed(w *bitWriter, bits int) {
	w.f(bits, s.pick(1<<bits))
	w.flag(s.chance(2))
}

func (s *synth) prob(w *bitWriter) {
	coded := s.chance(2)
	w.flag(coded)
	if coded {
		w.f(8, s.pick(255)) // 255 itself would read as "not coded"
	}
}

func (s *synth) color(w *bitWriter) {
	if s.profile >= 2 {
		w.flag(s.depth == 12)
	}
	space := s.pick(7)
	if (s.profile == 1 || s.profile == 3) && s.subX == 0 && s.subY == 0 && s.chance(4) {
		w.f(3, CSRGB)
		w.f(1, 0) // reserved
		return
	}
	w.f(3, space)
	w.flag(s.chance(2))
	if s.profile == 1 || s.profile == 3 {
		w.f(1, s.subX)
		w.f(1, s.subY)
		w.f(1, 0)
	}
}

func (s *synth) size(w *bitWriter, size [2]int) {
	w.f(16, uint32(size[0]-1))
	w.f(16, uint32(size[1]-1))
}

func (s *synth) renderSize(w *bitWriter) {
	different := s.chance(3)
	w.flag(different)
	if different {
		w.f(16, s.pick(65536))
		w.f(16, s.pick(65536))
	}
}

// frame writes one frame.
func (s *synth) frame(first bool) ([]byte, frameInfo) {
	w := &bitWriter{}
	var info frameInfo
	for i := range s.refs {
		info.before[i] = -1
		if s.refs[i].filled {
			info.before[i] = s.refs[i].id
		}
	}
	w.f(2, 2)
	w.f(1, s.profile&1)
	w.f(1, s.profile>>1)
	if s.profile == 3 {
		w.f(1, 0)
	}
	if !first && s.chance(8) {
		idx := s.pick(8)
		for !s.refs[idx].filled {
			idx = s.pick(8)
		}
		w.f(1, 1)
		w.f(3, idx)
		info.existing, info.shown, info.id = true, true, s.refs[idx].id
		return w.b, info
	}
	w.f(1, 0)
	key := first || s.chance(12)
	show := s.chance(2)
	resilient := s.chance(6)
	w.flag(!key)
	w.flag(show)
	w.flag(resilient)
	info.shown = show
	size := s.sizes[s.pick(len(s.sizes))]
	refresh := uint32(0xff)
	if key {
		w.f(24, 0x498342)
		s.color(w)
		s.size(w, size)
		s.renderSize(w)
	} else {
		intraOnly := false
		if !show {
			intraOnly = s.chance(5)
			w.flag(intraOnly)
		}
		if !resilient {
			w.f(2, s.pick(4))
		}
		refresh = s.pick(256)
		if intraOnly {
			w.f(24, 0x498342)
			if s.profile > 0 {
				s.color(w)
			}
			w.f(8, refresh)
			s.size(w, size)
			s.renderSize(w)
		} else {
			info.inter = true
			w.f(8, refresh)
			var idx [3]uint32
			for i := range idx {
				idx[i] = s.pick(8)
				for !s.refs[idx[i]].filled {
					idx[i] = s.pick(8)
				}
				info.refsNamed[i] = s.refs[idx[i]].id
				w.f(3, idx[i])
				w.flag(s.chance(3))
			}
			found := s.r.IntN(5) - 1
			if found > 2 {
				found = 0
			}
			for i := range 3 {
				w.flag(i == found)
				if i == found {
					size = s.refs[idx[i]].size
					break
				}
			}
			if found < 0 {
				s.size(w, size)
			}
			s.renderSize(w)
			w.flag(s.chance(2)) // allow_high_precision_mv
			switchable := s.chance(2)
			w.flag(switchable)
			if !switchable {
				w.f(2, s.pick(4))
			}
		}
	}
	if !resilient {
		w.flag(s.chance(2))
		w.flag(s.chance(2))
	}
	w.f(2, s.pick(4)) // frame_context_idx
	// loop_filter_params
	w.f(6, s.pick(64))
	w.f(3, s.pick(8))
	enabled := s.chance(2)
	w.flag(enabled)
	if enabled {
		update := s.chance(2)
		w.flag(update)
		if update {
			for range 6 {
				coded := s.chance(2)
				w.flag(coded)
				if coded {
					s.signed(w, 6)
				}
			}
		}
	}
	// quantization_params
	w.f(8, s.pick(256))
	for range 3 {
		coded := s.chance(3)
		w.flag(coded)
		if coded {
			w.f(4, 1+s.pick(15))
			w.flag(s.chance(2))
		}
	}
	// segmentation_params
	seg := s.chance(2)
	w.flag(seg)
	if seg {
		update := s.chance(2)
		w.flag(update)
		if update {
			for range 7 {
				s.prob(w)
			}
			temporal := s.chance(2)
			w.flag(temporal)
			if temporal {
				for range 3 {
					s.prob(w)
				}
			}
		}
		data := s.chance(2)
		w.flag(data)
		if data {
			w.flag(s.chance(2))
			for range maxSegments {
				for j := range segLvlMax {
					on := s.chance(3)
					w.flag(on)
					if !on {
						continue
					}
					w.f(featureBits[j], s.pick(1<<featureBits[j]))
					if featureSigned[j] {
						w.flag(s.chance(2))
					}
				}
			}
		}
	}
	// tile_info
	sb64 := (size[0] + 63) >> 6
	lo, hi := 0, 1
	for 64<<lo < sb64 {
		lo++
	}
	for sb64>>hi >= 4 {
		hi++
	}
	hi--
	cols := lo + s.r.IntN(hi-lo+1)
	for i := lo; i < cols; i++ {
		w.f(1, 1)
	}
	if cols < hi {
		w.f(1, 0)
	}
	rows := s.pick(3)
	w.flag(rows > 0)
	if rows > 0 {
		w.flag(rows > 1)
	}
	compressed := 1 + s.pick(20)
	w.f(16, compressed)
	for w.n%8 != 0 {
		w.f(1, 0)
	}
	out := w.b
	for range compressed {
		out = append(out, byte(s.pick(256)))
	}
	tiles := 1 << cols << rows
	for i := range tiles {
		n := s.r.IntN(6)
		if i < tiles-1 {
			out = append(out, 0, 0, 0, byte(n))
		} else {
			n++ // so that no frame ends like a superframe index
		}
		for range n {
			out = append(out, 0x11)
		}
	}
	// Commit.
	s.pictures++
	info.id = s.pictures
	for i := range s.refs {
		if refresh>>i&1 != 0 {
			s.refs[i].filled, s.refs[i].size, s.refs[i].id = true, size, s.pictures
		}
	}
	return out, info
}

// superframe joins frames with a superframe index.
func superframe(frames [][]byte, mag int) []byte {
	var out []byte
	for _, f := range frames {
		out = append(out, f...)
	}
	marker := byte(0xc0 | (mag-1)<<3 | (len(frames) - 1))
	out = append(out, marker)
	for _, f := range frames {
		for j := range mag {
			out = append(out, byte(len(f)>>(8*j)))
		}
	}
	return append(out, marker)
}

// synthStream writes n packets, some of them superframes.
func synthStream(seed uint64, n int) ([][]byte, []frameInfo) {
	s := &synth{r: rand.New(rand.NewPCG(seed, 9))}
	s.profile = uint32(seed % 4)
	s.depth = 8
	if s.profile >= 2 {
		s.depth = 10 + 2*s.pick(2)
	}
	s.subX, s.subY = 1, 1
	if s.profile == 1 || s.profile == 3 {
		formats := [][2]uint32{{0, 0}, {1, 0}, {0, 1}}
		f := formats[seed/4%3]
		s.subX, s.subY = f[0], f[1]
	}
	// Sizes within a factor of two, so that any can predict from any.
	s.sizes = [][2]int{{96, 64}, {128, 96}, {160, 128}, {192, 120}}
	if seed%5 == 0 {
		s.sizes = [][2]int{{2048, 64}, {2560, 80}, {4096, 96}}
	}
	var packets [][]byte
	var infos []frameInfo
	for i := range n {
		count := 1
		if i > 0 && s.chance(4) {
			count = 2 + s.r.IntN(3)
		}
		var frames [][]byte
		for k := range count {
			f, info := s.frame(i == 0 && k == 0)
			frames = append(frames, f)
			infos = append(infos, info)
		}
		if count == 1 {
			packets = append(packets, frames[0])
		} else {
			packets = append(packets, superframe(frames, 2+s.r.IntN(3)))
		}
	}
	return packets, infos
}

// checkSlots follows which picture each slot holds and checks that every
// reference a picture reads holds what the stream meant.
func checkSlots(t *testing.T, pics []Picture, infos []frameInfo) {
	t.Helper()
	var content [NumSlots]int
	for i := range content {
		content[i] = -1
	}
	for n, p := range pics {
		info := infos[n]
		for i, r := range p.Refs {
			got := -1
			if r.Slot >= 0 {
				got = content[r.Slot]
			}
			if got != info.before[i] {
				t.Fatalf("picture %d: reference %d holds %d, want %d", n, i, got, info.before[i])
			}
		}
		if info.inter {
			for i, slot := range p.RefSlots {
				if slot < 0 || content[slot] != info.refsNamed[i] {
					t.Fatalf("picture %d: named reference %d is slot %d", n, i, slot)
				}
				if slot == p.Slot {
					t.Fatalf("picture %d decodes into a slot it reads", n)
				}
			}
		}
		if info.existing {
			if p.Slot != -1 || !p.Show || content[p.ShownSlot] != info.id {
				t.Fatalf("picture %d: show_existing shows slot %d", n, p.ShownSlot)
			}
			continue
		}
		content[p.Slot] = info.id
		if p.Show != info.shown || (p.Show && p.ShownSlot != p.Slot) {
			t.Fatalf("picture %d: shown %v slot %d", n, p.Show, p.ShownSlot)
		}
		for _, f := range p.Free {
			for _, r := range p.Refs {
				if r.Slot == f && p.Header.RefreshFrameFlags == 0 {
					t.Fatalf("picture %d: slot %d is free and referenced", n, f)
				}
			}
		}
	}
}

func TestSynthetic(t *testing.T) {
	ffmpeg := true
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		ffmpeg = false
	}
	for seed := range uint64(40) {
		packets, infos := synthStream(seed, 60)
		var d Decoder
		var pics []Picture
		for n, packet := range packets {
			p, err := d.Decode(packet)
			if err != nil {
				t.Fatalf("seed %d packet %d: %v", seed, n, err)
			}
			pics = append(pics, p...)
		}
		if len(pics) != len(infos) {
			t.Fatalf("seed %d: %d pictures, wrote %d", seed, len(pics), len(infos))
		}
		checkSlots(t, pics, infos)
		if ffmpeg {
			path := filepath.Join(t.TempDir(), "synth.ivf")
			if err := os.WriteFile(path, streamtest.MakeIVF("VP90", 128, 96, packets), 0o644); err != nil {
				t.Fatal(err)
			}
			compare(t, path)
		}
		if t.Failed() {
			t.Fatalf("seed %d", seed)
		}
	}
}
