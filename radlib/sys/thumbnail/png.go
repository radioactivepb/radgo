package thumbnail

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"strconv"
	"strings"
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

// readInfo reads the size and text chunks of a PNG file. It checks the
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
		case "tEXt", "zTXt", "iTXt":
			ti.addText(typ, data)
		case "IEND":
			return ti, nil
		}
		p += 12 + int(size)
	}
}

// maxText bounds what a compressed text chunk may inflate to: far over
// any URI.
const maxText = 64 << 10

// addText records a text chunk, the first of each key. The standard asks for tEXt; KDE (Qt) compresses a long
// value, the URI among them, into a zTXt chunk and would write iTXt for
// text outside Latin-1. Only the three keys the validity check reads are
// inflated, so a file costs at most three such chunks.
func (ti *thumbInfo) addText(typ string, data []byte) {
	k, v, ok := bytes.Cut(data, []byte{0})
	if !ok {
		return
	}
	key := string(k)
	if typ != "tEXt" && key != "Thumb::URI" && key != "Thumb::MTime" && key != "Thumb::Size" {
		return
	}
	if _, dup := ti.text[key]; dup {
		return
	}
	compressed := false
	switch typ {
	case "zTXt": // method (0 is zlib), compressed text
		if len(v) < 1 || v[0] != 0 {
			return
		}
		v, compressed = v[1:], true
	case "iTXt": // flag, method, language, 0, translated key, 0, text
		if len(v) < 2 || v[0] > 1 || v[0] == 1 && v[1] != 0 {
			return
		}
		compressed = v[0] == 1
		_, rest, ok := bytes.Cut(v[2:], []byte{0})
		if !ok {
			return
		}
		if _, v, ok = bytes.Cut(rest, []byte{0}); !ok {
			return
		}
	}
	if compressed {
		z, err := zlib.NewReader(bytes.NewReader(v))
		if err != nil {
			return
		}
		v, err = io.ReadAll(io.LimitReader(z, maxText+1))
		if err != nil || len(v) > maxText {
			return
		}
	}
	ti.text[key] = string(v)
}

// valid reports whether the thumbnail's chunks match src.
func (ti thumbInfo) valid(src Source) error {
	if u, ok := ti.text["Thumb::URI"]; !ok || u != src.URI {
		return errors.New("Thumb::URI does not match")
	}
	// The standard says whole seconds. Tumbler (Xfce) adds a fraction,
	// "1700000000.123456", of which GIO too reads the seconds only.
	sec, frac, _ := strings.Cut(ti.text["Thumb::MTime"], ".")
	mt, err := strconv.ParseInt(sec, 10, 64)
	if err != nil || mt != src.MTime.Unix() || strings.Trim(frac, "0123456789") != "" {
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
