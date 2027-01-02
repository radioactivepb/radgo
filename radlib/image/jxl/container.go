package jxl

import (
	"bytes"
	"encoding/binary"
	"io"

	"git.radon.win/radon/radgo/radlib/compress/brotli"
)

const (
	signatureBox = "\x00\x00\x00\x0cJXL \r\n\x87\n"
	bareMagic    = "\xff\x0a"

	// maxMetadata bounds what a compressed box becomes.
	maxMetadata = 64 << 20
)

// container is what the boxes of a file hold.
type container struct {
	stream   []byte
	exif     []byte
	exifBox  []byte
	xmp      []byte
	jpeg     []byte // what a JPEG needs next to the picture
	hasBoxes bool
}

// readContainer takes a file apart. A file that is cut short gives what it has.
func readContainer(data []byte) *container {
	c := &container{}
	if !bytes.HasPrefix(data, []byte(signatureBox)) {
		if !bytes.HasPrefix(data, []byte(bareMagic)) {
			fail("no JPEG XL signature")
		}
		c.stream = data
		return c
	}
	c.hasBoxes = true
	parts := map[uint32][]byte{}
	last, whole := uint32(0), false
	budget := maxMetadata
	for data = data[len(signatureBox):]; len(data) >= 8; {
		size := uint64(binary.BigEndian.Uint32(data))
		kind := string(data[4:8])
		head := uint64(8)
		switch {
		case size == 1:
			if len(data) < 16 {
				fail("box %q", kind)
			}
			size, head = binary.BigEndian.Uint64(data[8:]), 16
		case size == 0:
			size = uint64(len(data))
		}
		if size < head {
			fail("box %q", kind)
		}
		size = min(size, uint64(len(data)))
		body := data[head:size]
		data = data[size:]
		if kind == "brob" {
			if len(body) < 4 {
				fail("box %q", kind)
			}
			kind = string(body[:4])
			body = body[4:]
			if kind != "Exif" && kind != "xml " {
				continue
			}
			r := brotli.NewReader(bytes.NewReader(body))
			plain, err := io.ReadAll(io.LimitReader(r, int64(budget)+1))
			r.Close()
			if err != nil {
				continue // metadata alone doesn't make a picture unusable
			}
			if budget -= len(plain); budget < 0 {
				tooLarge("metadata")
			}
			body = plain
		}
		switch kind {
		case "jxlc":
			if c.stream == nil {
				c.stream = body
			}
		case "jxlp":
			if len(body) < 4 {
				fail("box %q", kind)
			}
			index := binary.BigEndian.Uint32(body)
			if index>>31 != 0 {
				index &= 1<<31 - 1
				last, whole = index, true
			}
			if _, twice := parts[index]; twice {
				fail("part %d of the picture is there twice", index)
			}
			parts[index] = body[4:]
		case "jbrd":
			c.jpeg = body
		case "Exif":
			// The first four bytes say where the TIFF header is after them.
			if len(body) >= 4 && c.exif == nil {
				if skip := uint64(binary.BigEndian.Uint32(body)); skip <= uint64(len(body)-4) {
					c.exif, c.exifBox = body[4+skip:], body
				}
			}
		case "xml ":
			if c.xmp == nil {
				c.xmp = body
			}
		}
	}
	if c.stream == nil {
		total := 0
		var order [][]byte
		for i := uint32(0); ; i++ {
			p, ok := parts[i]
			if !ok {
				break
			}
			order = append(order, p)
			total += len(p)
			if whole && i == last {
				break
			}
		}
		if len(order) == 1 {
			c.stream = order[0]
		} else {
			c.stream = make([]byte, 0, total)
			for _, p := range order {
				c.stream = append(c.stream, p...)
			}
		}
	}
	return c
}
