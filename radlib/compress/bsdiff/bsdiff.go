// Package bsdiff creates and applies binary patches in the BSDIFF40
// format of Colin Percival's bsdiff 4, as written by bsdiff(1) and read
// by bspatch(1).
//
// A patch is small when the new file is a modest edit of the old one,
// such as a rebuilt executable after a code change: matching regions are
// stored as byte differences, which are mostly zeros and compress well.
// Besides its two inputs, Diff needs live heap of about 12 times the old
// file's size when the new file is about as large, and up to about 19
// times at peak with the default GOGC. Of that, 4 bytes per old byte are
// a suffix array of it, and the rest is the differences and their
// compression. Diff refuses an old file of 2^31-1 bytes or more. Patch
// needs the old and new files in memory.
//
// For large inputs a Zstandard patch (compress/zstd with the old file as
// a raw dictionary, as `zstd --patch-from` makes) is much faster to
// create; bsdiff patches are usually smaller.
//
// # Quick start
//
//	patch, err := bsdiff.Diff(oldBin, newBin)
//	if err != nil {
//		log.Fatal(err)
//	}
//	got, err := bsdiff.Patch(oldBin, patch) // got equals newBin
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package bsdiff

import (
	"bytes"
	stdbzip2 "compress/bzip2"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/compress/bzip2"
	"git.radon.win/radon/radgo/radlib/compress/internal/sais"
)

const magic = "BSDIFF40"

// maxEmpty is how many control entries in a row may produce no output.
const maxEmpty = 1024

// ErrCorrupt reports a patch that is malformed or was made for a
// different old file.
var ErrCorrupt = errors.New("bsdiff: corrupt patch")

// header is the 32-byte patch header.
type header struct {
	ctrlLen, diffLen, newSize int64
}

func parseHeader(p []byte) (header, error) {
	if len(p) < 32 || string(p[:8]) != magic {
		return header{}, ErrCorrupt
	}
	h := header{offtin(p[8:]), offtin(p[16:]), offtin(p[24:])}
	if h.ctrlLen < 0 || h.diffLen < 0 || h.newSize < 0 ||
		h.ctrlLen > int64(len(p)-32) || h.diffLen > int64(len(p)-32)-h.ctrlLen {
		return header{}, ErrCorrupt
	}
	return h, nil
}

// NewSize returns the size of the file that patch produces, from its
// header, so a caller can check it before applying the patch.
func NewSize(patch []byte) (int64, error) {
	h, err := parseHeader(patch)
	return h.newSize, err
}

// Patch applies a BSDIFF40 patch to old and returns the new file.
//
// The output grows as it is produced, so a header that claims a huge size
// costs nothing until the data is really there; check NewSize first if
// the patch is not trusted and the size matters.
func Patch(old, patch []byte) ([]byte, error) {
	h, err := parseHeader(patch)
	if err != nil {
		return nil, err
	}
	body := patch[32:]
	ctrl := stdbzip2.NewReader(bytes.NewReader(body[:h.ctrlLen]))
	diff := stdbzip2.NewReader(bytes.NewReader(body[h.ctrlLen : h.ctrlLen+h.diffLen]))
	extra := stdbzip2.NewReader(bytes.NewReader(body[h.ctrlLen+h.diffLen:]))

	out := make([]byte, 0, min(h.newSize, int64(len(old))+int64(len(patch))*4, 1<<30))
	var oldPos int64
	var cbuf [24]byte
	empty := 0
	for int64(len(out)) < h.newSize {
		if _, err := io.ReadFull(ctrl, cbuf[:]); err != nil {
			return nil, corrupt(err)
		}
		x, y, z := offtin(cbuf[:]), offtin(cbuf[8:]), offtin(cbuf[16:])
		newPos := int64(len(out))
		if x < 0 || y < 0 || x > h.newSize-newPos || y > h.newSize-newPos-x {
			return nil, ErrCorrupt
		}
		// A control entry that adds no output only moves the old
		// position. bsdiff never needs a run of them, and a compressed
		// control stream can hold billions, so a long run is refused
		// rather than spun through.
		if x == 0 && y == 0 {
			if empty++; empty > maxEmpty {
				return nil, ErrCorrupt
			}
		} else {
			empty = 0
		}
		start := len(out)
		out, err = readN(out, diff, x)
		if err != nil {
			return nil, err
		}
		seg := out[start:]
		// Add old bytes where the old position is in range, as bspatch
		// does.
		lo := max(0, -oldPos)
		hi := min(x, int64(len(old))-oldPos)
		for i := lo; i < hi; i++ {
			seg[i] += old[oldPos+i]
		}
		oldPos += x
		out, err = readN(out, extra, y)
		if err != nil {
			return nil, err
		}
		oldPos += z
	}
	// Read each stream to its end so bzip2 checks its CRC.
	for _, r := range []io.Reader{ctrl, diff, extra} {
		if n, err := r.Read(cbuf[:1]); n != 0 || err != io.EOF {
			if err == nil || err == io.EOF {
				return nil, ErrCorrupt
			}
			return nil, corrupt(err)
		}
	}
	return out, nil
}

func readN(out []byte, r io.Reader, n int64) ([]byte, error) {
	for n > 0 {
		if len(out) == cap(out) {
			out = append(out, 0)[:len(out)]
		}
		chunk := min(n, int64(cap(out)-len(out)))
		m, err := io.ReadFull(r, out[len(out):len(out)+int(chunk)])
		out = out[:len(out)+m]
		if err != nil {
			return nil, corrupt(err)
		}
		n -= int64(m)
	}
	return out, nil
}

func corrupt(err error) error {
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return ErrCorrupt
	}
	return fmt.Errorf("%w: %v", ErrCorrupt, err)
}

// offtin reads bsdiff's sign-and-magnitude little-endian integer.
func offtin(b []byte) int64 {
	v := binary.LittleEndian.Uint64(b)
	n := int64(v &^ (1 << 63))
	if v>>63 != 0 {
		n = -n
	}
	return n
}

func offtout(b []byte, n int64) {
	v := uint64(n)
	if n < 0 {
		v = uint64(-n) | 1<<63
	}
	binary.LittleEndian.PutUint64(b, v)
}

// Diff returns a BSDIFF40 patch that turns old into new. It fails if
// old is 2^31-1 bytes or longer.
func Diff(old, new []byte) ([]byte, error) {
	var b bytes.Buffer
	if err := DiffTo(&b, old, new); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// DiffTo writes a BSDIFF40 patch that turns old into new to w. The old
// file must be smaller than 2^31-1 bytes, as for Diff.
func DiffTo(w io.Writer, old, new []byte) error {
	if err := checkOldSize(int64(len(old))); err != nil {
		return err
	}
	var ctrl, diff, extra []byte
	var sa []int32
	if len(old) > 0 {
		sa = sais.Bytes(old)
	}
	oldSize, newSize := len(old), len(new)
	var scan, pos, length, lastScan, lastPos, lastOffset int
	var cbuf [24]byte
	for scan < newSize {
		oldScore := 0
		scan += length
		scsc := scan
		for ; scan < newSize; scan++ {
			length, pos = search(sa, old, new[scan:])
			for ; scsc < scan+length; scsc++ {
				if scsc+lastOffset < oldSize && old[scsc+lastOffset] == new[scsc] {
					oldScore++
				}
			}
			if length == oldScore && length != 0 || length > oldScore+8 {
				break
			}
			if scan+lastOffset < oldSize && old[scan+lastOffset] == new[scan] {
				oldScore--
			}
		}
		if length == oldScore && scan != newSize {
			continue
		}
		// Extend the previous match forward and this one backward.
		s, sf, lenf := 0, 0, 0
		for i := 0; lastScan+i < scan && lastPos+i < oldSize; {
			if old[lastPos+i] == new[lastScan+i] {
				s++
			}
			i++
			if s*2-i > sf*2-lenf {
				sf, lenf = s, i
			}
		}
		lenb := 0
		if scan < newSize {
			s, sb := 0, 0
			for i := 1; scan >= lastScan+i && pos >= i; i++ {
				if old[pos-i] == new[scan-i] {
					s++
				}
				if s*2-i > sb*2-lenb {
					sb, lenb = s, i
				}
			}
		}
		if lastScan+lenf > scan-lenb {
			overlap := lastScan + lenf - (scan - lenb)
			s, ss, lens := 0, 0, 0
			for i := 0; i < overlap; i++ {
				if new[lastScan+lenf-overlap+i] == old[lastPos+lenf-overlap+i] {
					s++
				}
				if new[scan-lenb+i] == old[pos-lenb+i] {
					s--
				}
				if s > ss {
					ss, lens = s, i+1
				}
			}
			lenf += lens - overlap
			lenb -= lens
		}
		for i := 0; i < lenf; i++ {
			diff = append(diff, new[lastScan+i]-old[lastPos+i])
		}
		extra = append(extra, new[lastScan+lenf:scan-lenb]...)
		offtout(cbuf[0:], int64(lenf))
		offtout(cbuf[8:], int64(scan-lenb-(lastScan+lenf)))
		offtout(cbuf[16:], int64(pos-lenb-(lastPos+lenf)))
		ctrl = append(ctrl, cbuf[:]...)
		lastScan, lastPos, lastOffset = scan-lenb, pos-lenb, pos-scan
	}

	cz, err := bz(ctrl)
	if err != nil {
		return err
	}
	dz, err := bz(diff)
	if err != nil {
		return err
	}
	ez, err := bz(extra)
	if err != nil {
		return err
	}
	var hdr [32]byte
	copy(hdr[:], magic)
	offtout(hdr[8:], int64(len(cz)))
	offtout(hdr[16:], int64(len(dz)))
	offtout(hdr[24:], int64(newSize))
	for _, b := range [][]byte{hdr[:], cz, dz, ez} {
		if _, err := w.Write(b); err != nil {
			return err
		}
	}
	return nil
}

// checkOldSize refuses an old file Diff cannot index: the suffix array
// holds len(old)+1 int32 offsets, so len(old) is at most 2^31-2. The
// BSDIFF40 format has 63-bit sizes; this limit is Diff's alone.
func checkOldSize(n int64) error {
	if n >= 1<<31-1 {
		return errors.New("bsdiff: old file is 2^31-1 bytes or more")
	}
	return nil
}

func bz(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	w, err := bzip2.NewWriter(&buf, nil)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(b); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// search finds the longest match for a prefix of new among the suffixes
// of old, by binary search over the suffix array.
func search(sa []int32, old, new []byte) (length, pos int) {
	if len(sa) == 0 {
		return 0, 0
	}
	st, en := 0, len(sa)-1
	for en-st >= 2 {
		x := st + (en-st)/2
		p := int(sa[x])
		m := min(len(old)-p, len(new))
		if bytes.Compare(old[p:p+m], new[:m]) < 0 {
			st = x
		} else {
			en = x
		}
	}
	a, b := int(sa[st]), int(sa[en])
	x, y := matchLen(old[a:], new), matchLen(old[b:], new)
	if x > y {
		return x, a
	}
	return y, b
}

func matchLen(a, b []byte) int {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}
