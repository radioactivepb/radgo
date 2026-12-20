package websocket

import (
	"bytes"
	"compress/flate"
	"io"
)

// compressor deflates outgoing messages. Without context takeover each
// message is an independent deflate stream; with it, one stream continues
// across messages and each message ends with a sync flush.
type compressor struct {
	level    int
	takeover bool
	w        *flate.Writer
	buf      bytes.Buffer
}

func newCompressor(level int, takeover bool) *compressor {
	if level == 0 || level < flate.HuffmanOnly || level > flate.BestCompression {
		level = flate.BestSpeed
	}
	return &compressor{level: level, takeover: takeover}
}

func (c *compressor) compress(p []byte) []byte {
	c.buf.Reset()
	if c.w == nil {
		c.w, _ = flate.NewWriter(&c.buf, c.level)
	} else if !c.takeover {
		c.w.Reset(&c.buf)
	}
	c.w.Write(p)
	c.w.Flush()
	b := c.buf.Bytes()
	// Drop the 00 00 ff ff of the sync flush (RFC 7692 7.2.1).
	if len(b) >= 4 && b[len(b)-4] == 0 && b[len(b)-3] == 0 && b[len(b)-2] == 0xff && b[len(b)-1] == 0xff {
		b = b[:len(b)-4]
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

// decompressor inflates incoming messages. With context takeover, the last
// 32 KiB of output is the dictionary for the next message, which is
// exactly the sliding window the server's compressor kept.
type decompressor struct {
	takeover bool
	fr       io.ReadCloser
	window   []byte
}

const windowSize = 32 << 10

func newDecompressor(takeover bool) *decompressor { return &decompressor{takeover: takeover} }

type inflater struct {
	d  *decompressor
	fr io.Reader
}

func (r *inflater) Read(p []byte) (int, error) {
	n, err := r.fr.Read(p)
	if n > 0 && r.d.takeover {
		r.d.window = append(r.d.window, p[:n]...)
		if len(r.d.window) > 2*windowSize {
			r.d.window = append(r.d.window[:0], r.d.window[len(r.d.window)-windowSize:]...)
		}
	}
	return n, err
}

func (d *decompressor) start(src io.Reader) io.Reader {
	var dict []byte
	if d.takeover {
		dict = d.window
		if len(dict) > windowSize {
			dict = dict[len(dict)-windowSize:]
		}
	}
	if d.fr == nil {
		d.fr = flate.NewReaderDict(src, dict)
	} else {
		d.fr.(flate.Resetter).Reset(src, dict)
	}
	return &inflater{d: d, fr: d.fr}
}
