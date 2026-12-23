package age

import (
	"crypto/cipher"
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/crypto/chacha20poly1305"
)

// STREAM (age spec, "Payload"): 64 KiB plaintext chunks, each sealed
// with ChaCha20-Poly1305 under an 11-byte big-endian counter and a final
// flag byte.

const (
	chunkSize    = 64 << 10
	encChunkSize = chunkSize + chacha20poly1305.Overhead
	lastFlag     = 1
)

type streamNonce [chacha20poly1305.NonceSize]byte

func (n *streamNonce) next() error {
	for i := len(n) - 2; i >= 0; i-- {
		n[i]++
		if n[i] != 0 {
			return nil
		}
	}
	return errors.New("age: payload too long")
}

func newAEAD(key []byte) cipher.AEAD {
	a, err := chacha20poly1305.New(key)
	if err != nil {
		panic(err)
	}
	return a
}

type streamWriter struct {
	aead  cipher.AEAD
	dst   io.Writer
	nonce streamNonce
	buf   []byte // pending plaintext, at most chunkSize
	out   []byte
	err   error
}

func newStreamWriter(key []byte, dst io.Writer) *streamWriter {
	return &streamWriter{
		aead: newAEAD(key),
		dst:  dst,
		buf:  make([]byte, 0, chunkSize),
		out:  make([]byte, 0, encChunkSize),
	}
}

// Write buffers p, sealing a chunk each time a full one is followed by
// more data (the last chunk is sealed by Close).
func (w *streamWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n := 0
	for len(p) > 0 {
		if len(w.buf) == chunkSize {
			if err := w.flush(false); err != nil {
				return n, err
			}
		}
		k := copy(w.buf[len(w.buf):chunkSize], p)
		w.buf = w.buf[:len(w.buf)+k]
		p = p[k:]
		n += k
	}
	return n, nil
}

func (w *streamWriter) flush(last bool) error {
	if last {
		w.nonce[len(w.nonce)-1] = lastFlag
	}
	w.out = w.aead.Seal(w.out[:0], w.nonce[:], w.buf, nil)
	if _, err := w.dst.Write(w.out); err != nil {
		w.err = err
		return err
	}
	w.buf = w.buf[:0]
	if err := w.nonce.next(); err != nil {
		w.err = err
		return err
	}
	return nil
}

// Close seals the last chunk. It does not close the underlying writer.
func (w *streamWriter) Close() error {
	if w.err != nil {
		if w.err == errClosed {
			return nil
		}
		return w.err
	}
	if err := w.flush(true); err != nil {
		return err
	}
	w.err = errClosed
	return nil
}

var errClosed = errors.New("age: write after Close")

type streamReader struct {
	aead  cipher.AEAD
	src   io.Reader
	nonce streamNonce
	first bool
	buf   []byte // ciphertext, plus one byte to look ahead
	held  int    // bytes in buf already read past the current chunk (0 or 1)
	pbuf  []byte // plaintext of the current chunk
	plain []byte // decrypted, not yet returned
	err   error
}

func newStreamReader(key []byte, src io.Reader) *streamReader {
	return &streamReader{
		aead:  newAEAD(key),
		src:   src,
		first: true,
		buf:   make([]byte, encChunkSize+1),
		pbuf:  make([]byte, 0, chunkSize),
	}
}

func payloadErr(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrCorruptPayload}, args...)...)
}

func (r *streamReader) Read(p []byte) (int, error) {
	for len(r.plain) == 0 {
		if r.err != nil {
			return 0, r.err
		}
		if len(p) == 0 {
			return 0, nil
		}
		r.plain, r.err = r.readChunk()
	}
	n := copy(p, r.plain)
	r.plain = r.plain[n:]
	return n, nil
}

// readChunk decrypts the next chunk. Its error is io.EOF after the last
// chunk, returned along with that chunk's plaintext.
func (r *streamReader) readChunk() ([]byte, error) {
	// buf[0:held] holds a byte read ahead by the previous call.
	n, err := io.ReadFull(r.src, r.buf[r.held:])
	n += r.held
	r.held = 0
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, err
	}
	more := err == nil // a byte follows this chunk
	ct := r.buf[:min(n, encChunkSize)]
	if len(ct) < chacha20poly1305.Overhead {
		if n == 0 && !r.first {
			return nil, payloadErr("missing final chunk")
		}
		return nil, payloadErr("truncated chunk")
	}
	last := len(ct) < encChunkSize
	if last {
		r.nonce[len(r.nonce)-1] = lastFlag
	}
	out, err := r.aead.Open(r.pbuf[:0], r.nonce[:], ct, nil)
	if err != nil && !last {
		// A full chunk may be the last one.
		last = true
		r.nonce[len(r.nonce)-1] = lastFlag
		out, err = r.aead.Open(r.pbuf[:0], r.nonce[:], ct, nil)
	}
	if err != nil {
		return nil, payloadErr("chunk failed to authenticate")
	}
	first := r.first
	r.first = false
	if !last {
		if more {
			r.buf[0] = r.buf[encChunkSize]
			r.held = 1
		}
		if err := r.nonce.next(); err != nil {
			return nil, err
		}
		return out, nil
	}
	if len(out) == 0 && !first {
		return nil, payloadErr("final chunk is empty")
	}
	if more {
		return out, payloadErr("data after final chunk")
	}
	return out, io.EOF
}
