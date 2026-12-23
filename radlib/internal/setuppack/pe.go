package setuppack

import (
	"encoding/binary"
	"errors"
	"io"
)

// peImage is what the payload needs to know of a PE program.
type peImage struct {
	end    int64 // where the last section's data ends, as the headers say
	signed bool  // there is a certificate table
	cert   int64 // where that starts in the file
}

var errNotPE = errors.New("not a PE program")

// maxSections is the Windows loader's own limit.
const maxSections = 96

// readAt fills b from off; the callers have checked that it is there.
func readAt(r io.ReaderAt, b []byte, off int64) error {
	n, err := r.ReadAt(b, off)
	if n == len(b) {
		return nil
	}
	if err == nil || err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return err
}

// readPE reads the headers of the PE program in r, which is size bytes
// long. All sizes and offsets in them are 32 bits, so sums in int64 do
// not overflow.
func readPE(r io.ReaderAt, size int64) (peImage, error) {
	var none peImage
	le := binary.LittleEndian
	var dos [64]byte
	if size < int64(len(dos)) {
		return none, errNotPE
	}
	if err := readAt(r, dos[:], 0); err != nil {
		return none, err
	}
	if dos[0] != 'M' || dos[1] != 'Z' {
		return none, errNotPE
	}
	// The signature and the COFF header.
	lf := int64(le.Uint32(dos[0x3c:]))
	var coff [24]byte
	if lf > size-int64(len(coff)) {
		return none, errNotPE
	}
	if err := readAt(r, coff[:], lf); err != nil {
		return none, err
	}
	if string(coff[:4]) != "PE\x00\x00" {
		return none, errNotPE
	}
	sections := int(le.Uint16(coff[6:]))
	optSize := int(le.Uint16(coff[20:]))
	opt := lf + int64(len(coff))
	if sections > maxSections || opt+int64(optSize+sections*40) > size {
		return none, errNotPE
	}
	// The optional header and the section table behind it.
	b := make([]byte, optSize+sections*40)
	if err := readAt(r, b, opt); err != nil {
		return none, err
	}
	if optSize < 2 {
		return none, errNotPE
	}
	var dirs int // the offset of the data directories
	switch le.Uint16(b) {
	case 0x10b: // PE32
		dirs = 96
	case 0x20b: // PE32+
		dirs = 112
	default:
		return none, errNotPE
	}
	if optSize < dirs {
		return none, errNotPE
	}
	img := peImage{end: int64(le.Uint32(b[60:]))} // SizeOfHeaders
	// Directory 4 is the certificate table.
	if le.Uint32(b[dirs-4:]) > 4 {
		if optSize < dirs+5*8 {
			return none, errNotPE
		}
		img.signed = le.Uint64(b[dirs+4*8:]) != 0
		img.cert = int64(le.Uint32(b[dirs+4*8:]))
	}
	for s := range sections {
		h := b[optSize+s*40:]
		if raw := le.Uint32(h[16:]); raw != 0 {
			img.end = max(img.end, int64(le.Uint32(h[20:]))+int64(raw))
		}
	}
	return img, nil
}

// round8 rounds n up to a multiple of 8, where an Authenticode signature
// starts.
func round8(n int64) int64 { return (n + 7) &^ 7 }
