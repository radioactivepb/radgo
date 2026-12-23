package thumbnail

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"strconv"
)

const pngSig = "\x89PNG\r\n\x1a\n"

// maxChunks bounds how many chunks readInfo walks in a thumbnail file.
const maxChunks = 4096

// maxThumbBytes bounds the size of a thumbnail file read from the cache.
// An xx-large (1024×1024) RGBA thumbnail stored uncompressed is about
// 4 MiB.
const maxThumbBytes = 16 << 20

// thumbInfo is what a thumbnail file says about itself.
type thumbInfo struct {
	w, h int
	text map[string]string
}

var errPNG = errors.New("not a PNG file")

// readInfo reads the size and tEXt chunks of a PNG file. It checks the
// structure only as far as it needs; png.Decode checks the rest.
func readInfo(b []byte) (thumbInfo, error) {
	var ti thumbInfo
	if len(b) < 8+8+13+4 || string(b[:8]) != pngSig || string(b[12:16]) != "IHDR" ||
		binary.BigEndian.Uint32(b[8:12]) != 13 {
		return ti, errPNG
	}
	ti.w = int(binary.BigEndian.Uint32(b[16:20]) & 0x7fffffff)
	ti.h = int(binary.BigEndian.Uint32(b[20:24]) & 0x7fffffff)
	ti.text = map[string]string{}
	p := 8
	for n := 0; ; n++ {
		if n == maxChunks {
			return ti, errors.New("too many PNG chunks")
		}
		if len(b)-p < 12 {
			return ti, errPNG
		}
		size := binary.BigEndian.Uint32(b[p:])
		typ := string(b[p+4 : p+8])
		if uint64(size) > uint64(len(b)-p-12) {
			return ti, errPNG
		}
		data := b[p+8 : p+8+int(size)]
		if crc32.ChecksumIEEE(b[p+4:p+8+int(size)]) != binary.BigEndian.Uint32(b[p+8+int(size):]) {
			return ti, errors.New("PNG chunk checksum mismatch")
		}
		switch typ {
		case "tEXt":
			if k, v, ok := bytes.Cut(data, []byte{0}); ok {
				if _, dup := ti.text[string(k)]; !dup {
					ti.text[string(k)] = string(v)
				}
			}
		case "IEND":
			return ti, nil
		}
		p += 12 + int(size)
	}
}

// valid reports whether the thumbnail's chunks match src.
func (ti thumbInfo) valid(src Source) error {
	if u, ok := ti.text["Thumb::URI"]; !ok || u != src.URI {
		return errors.New("Thumb::URI does not match")
	}
	mt, err := strconv.ParseInt(ti.text["Thumb::MTime"], 10, 64)
	if err != nil || mt != src.MTime.Unix() {
		return errors.New("Thumb::MTime does not match")
	}
	if s, ok := ti.text["Thumb::Size"]; ok && src.Size > 0 {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n != src.Size {
			return errors.New("Thumb::Size does not match")
		}
	}
	return nil
}

// encode writes img as a PNG with the given tEXt chunks (key, value
// pairs) placed after IHDR, as the standard recommends.
func encode(img image.Image, text []string) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("thumbnail: %w", err)
	}
	b := buf.Bytes()
	const ihdrEnd = 8 + 12 + 13
	out := make([]byte, 0, len(b)+256)
	out = append(out, b[:ihdrEnd]...)
	for i := 0; i+1 < len(text); i += 2 {
		out = appendChunk(out, "tEXt", text[i]+"\x00"+text[i+1])
	}
	return append(out, b[ihdrEnd:]...), nil
}

func appendChunk(b []byte, typ, data string) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(data)))
	start := len(b)
	b = append(b, typ...)
	b = append(b, data...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[start:]))
}
