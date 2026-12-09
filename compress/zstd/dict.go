package zstd

import (
	"encoding/binary"
	"errors"
)

const dictMagic = 0xEC30A437

// Dict is a Zstandard dictionary. A formatted dictionary (as written by
// `zstd --train` or BuildDict) carries an ID, entropy tables and starting
// repeat offsets in front of its content; a raw dictionary is content only
// and has ID 0.
type Dict struct {
	id      uint32
	content []byte
	rep     [3]int

	entropy bool
	// decoder tables
	huff       huffTable
	ll, of, ml fseTable
	// encoder tables
	huffEnc                *huffCTable
	llNorm, ofNorm, mlNorm []int16
	llLog, ofLog, mlLog    uint
}

// ParseDict reads a dictionary. Data that starts with the dictionary
// magic number is parsed as a formatted dictionary; anything else is used
// as raw content.
func ParseDict(b []byte) (*Dict, error) {
	if len(b) >= 8 && binary.LittleEndian.Uint32(b) == dictMagic {
		return parseFormatted(b)
	}
	return RawDict(b), nil
}

// RawDict returns a dictionary that is only content, with ID 0, as used by
// Compression Dictionary Transport (dcz) and `zstd --patch-from`.
func RawDict(content []byte) *Dict {
	return &Dict{content: append([]byte(nil), content...), rep: [3]int{1, 4, 8}}
}

// ID returns the dictionary ID, or 0 for a raw dictionary.
func (d *Dict) ID() uint32 { return d.id }

// Content returns the dictionary content (without header or tables).
func (d *Dict) Content() []byte { return d.content }

var errDict = errors.New("zstd: malformed dictionary")

func parseFormatted(b []byte) (*Dict, error) {
	d := &Dict{id: binary.LittleEndian.Uint32(b[4:]), entropy: true}
	src := b[8:]
	var dec decoder
	n, err := dec.readHuffTable(src)
	if err != nil {
		return nil, errDict
	}
	d.huff = dec.huff
	hw, err := huffWeightsFromTable(src[:n])
	if err != nil {
		return nil, errDict
	}
	d.huffEnc = hw
	src = src[n:]
	read := func(t *fseTable, norm *[]int16, log *uint, maxSym int, maxLog uint) error {
		nc, l, used, err := readNCount(src, maxSym, maxLog)
		if err != nil {
			return errDict
		}
		if err := buildFSE(t, nc, l); err != nil {
			return errDict
		}
		*norm, *log = nc, l
		src = src[used:]
		return nil
	}
	if err := read(&d.of, &d.ofNorm, &d.ofLog, 31, 8); err != nil {
		return nil, err
	}
	if err := read(&d.ml, &d.mlNorm, &d.mlLog, 52, 9); err != nil {
		return nil, err
	}
	if err := read(&d.ll, &d.llNorm, &d.llLog, 35, 9); err != nil {
		return nil, err
	}
	if len(src) < 12 {
		return nil, errDict
	}
	for i := range d.rep {
		d.rep[i] = int(binary.LittleEndian.Uint32(src[4*i:]))
	}
	d.content = append([]byte(nil), src[12:]...)
	for _, r := range d.rep {
		if r <= 0 || r > len(d.content) {
			return nil, errDict
		}
	}
	return d, nil
}

// huffWeightsFromTable rebuilds encoder code lengths from a Huffman table
// description, by decoding it into a table and reading each symbol's
// length back.
func huffWeightsFromTable(desc []byte) (*huffCTable, error) {
	var dec decoder
	if _, err := dec.readHuffTable(desc); err != nil {
		return nil, err
	}
	t := &huffCTable{}
	for _, e := range dec.huff.entries {
		t.nb[e.sym] = e.nbBits
	}
	t.finish()
	return t, nil
}
