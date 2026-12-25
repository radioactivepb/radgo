package vorbis

import (
	"encoding/binary"
	"fmt"
)

// ident is what the identification header says (section 4.2.2).
type ident struct {
	channels int
	rate     int
	blocks   [2]int // sizes of short and long blocks
}

func parseIdent(p []byte) (id ident, err error) {
	if len(p) < 30 || p[0] != 1 || string(p[1:7]) != "vorbis" {
		return id, badSetup("no identification header")
	}
	if v := binary.LittleEndian.Uint32(p[7:]); v != 0 {
		return id, fmt.Errorf("%w: version %d of the format", ErrUnsupported, v)
	}
	rate := binary.LittleEndian.Uint32(p[12:])
	id = ident{int(p[11]), int(rate), [2]int{1 << (p[28] & 15), 1 << (p[28] >> 4)}}
	switch {
	case id.channels == 0 || rate == 0 || rate > 1<<31-1:
		return id, badSetup("no channels or no usable sample rate")
	case id.blocks[0] < 64 || id.blocks[0] > id.blocks[1] || id.blocks[1] > 8192:
		return id, badSetup("wrong block sizes")
	case p[29]&1 == 0:
		return id, badSetup("wrong identification header")
	}
	return id, nil
}

// setup is the setup header (section 4.2.4).
type setup struct {
	books    []*codebook
	floors   []floor
	residues []residue
	mappings []mapping
	modes    []mode
}

type mapping struct {
	coupling []coupling
	mux      []uint8 // the submap of each channel
	submaps  []submap
}

type coupling struct{ magnitude, angle int }

type submap struct{ floor, residue int }

type mode struct {
	long    bool
	mapping int
}

// maxSetup is the largest setup header. Those of libvorbis have some
// thousand bytes.
const maxSetup = 1 << 20

// parseSetup reads the setup header. left is how much its codebooks may have.
// work is what reading it took, also when it failed: codebook entries, or as
// much.
func parseSetup(p []byte, channels int, left budget) (s *setup, work int, err error) {
	if len(p) > maxSetup {
		return nil, 0, fmt.Errorf("%w: setup header of %d bytes", ErrTooLarge, len(p))
	}
	if len(p) < 7 || p[0] != 5 || string(p[1:7]) != "vorbis" {
		return nil, 0, badSetup("no setup header")
	}
	var r bitReader
	r.reset(p[7:])
	had, books := left, 0
	defer func() {
		work = had.entries - max(left.entries, 0) + (had.vectors-left.vectors)/4 + books<<fastBits/4
	}()
	s = &setup{}
	for range r.read(8) + 1 {
		books++
		b, err := readCodebook(&r, &left)
		if err != nil {
			return nil, 0, err
		}
		s.books = append(s.books, b)
	}
	for range r.read(6) + 1 {
		if r.read(16) != 0 {
			return nil, 0, badSetup("unknown time domain transform")
		}
	}
	for range r.read(6) + 1 {
		f, err := s.readFloor(&r)
		if err != nil {
			return nil, 0, err
		}
		s.floors = append(s.floors, f)
	}
	for range r.read(6) + 1 {
		x, err := s.readResidue(&r)
		if err != nil {
			return nil, 0, err
		}
		s.residues = append(s.residues, x)
	}
	for range r.read(6) + 1 {
		m, err := s.readMapping(&r, channels)
		if err != nil {
			return nil, 0, err
		}
		s.mappings = append(s.mappings, m)
	}
	for range r.read(6) + 1 {
		m := mode{long: r.flag()}
		window, transform := r.read(16), r.read(16)
		m.mapping = int(r.read(8))
		if window != 0 || transform != 0 || m.mapping >= len(s.mappings) {
			return nil, 0, badSetup("wrong mode")
		}
		s.modes = append(s.modes, m)
	}
	if !r.flag() || r.end {
		return nil, 0, errSetupEnd
	}
	return s, 0, nil
}

func (s *setup) readMapping(r *bitReader, channels int) (m mapping, err error) {
	if r.read(16) != 0 {
		return m, badSetup("unknown kind of mapping")
	}
	submaps := 1
	if r.flag() {
		submaps = int(r.read(4)) + 1
	}
	if r.flag() {
		m.coupling = make([]coupling, r.read(8)+1)
		width := ilog(channels - 1)
		for i := range m.coupling {
			c := coupling{int(r.read(width)), int(r.read(width))}
			if c.magnitude == c.angle || c.magnitude >= channels || c.angle >= channels {
				return m, badSetup("wrong channel coupling")
			}
			m.coupling[i] = c
		}
	}
	if r.read(2) != 0 {
		return m, badSetup("reserved bits in a mapping are set")
	}
	m.mux = make([]uint8, channels)
	if submaps > 1 {
		for i := range m.mux {
			if m.mux[i] = uint8(r.read(4)); int(m.mux[i]) >= submaps {
				return m, badSetup("wrong submap")
			}
		}
	}
	for range submaps {
		r.read(8)
		x := submap{int(r.read(8)), int(r.read(8))}
		if x.floor >= len(s.floors) || x.residue >= len(s.residues) {
			return m, badSetup("wrong submap")
		}
		m.submaps = append(m.submaps, x)
	}
	if r.end {
		return m, errSetupEnd
	}
	return m, nil
}

// book returns the codebook with number n if it can be used: for vectors
// or for numbers.
func (s *setup) book(n int, vectors bool) (*codebook, error) {
	if n >= len(s.books) {
		return nil, badSetup("a codebook that is used is missing")
	}
	b := s.books[n]
	if vectors && (b.lookup == 0 || b.dims == 0) {
		return nil, badSetup("a codebook without vectors where they are needed")
	}
	return b, nil
}
