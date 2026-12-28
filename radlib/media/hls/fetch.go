package hls

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/net/retry"
)

// client fetches what the playlists name.
type client struct {
	http   *http.Client
	header http.Header
	retry  *retry.Options
	idle   time.Duration
}

// get returns the bytes of rawURL from off, length of them (-1: all from
// the start), and the address they came from after redirects. More than max
// bytes is an error.
func (c *client) get(ctx context.Context, rawURL string, off, length, max int64) (data []byte, from *url.URL, err error) {
	b := retry.NewBackoff(c.retry)
	for {
		data, from, err = c.try(ctx, rawURL, off, length, max)
		if err == nil {
			return data, from, nil
		}
		if ctx.Err() != nil {
			return nil, nil, fmt.Errorf("hls: %w", ctx.Err())
		}
		if werr := b.Wait(ctx, err); werr != nil {
			return nil, nil, fmt.Errorf("hls: %w", werr)
		}
	}
}

func (c *client) try(ctx context.Context, rawURL string, off, length, max int64) (data []byte, from *url.URL, err error) {
	if length > max {
		return nil, nil, retry.Permanent(ErrTooLarge)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The clock stops a server that says nothing; every read restarts it.
	var silent atomic.Bool
	var timer *time.Timer
	if c.idle > 0 {
		timer = time.AfterFunc(c.idle, func() {
			silent.Store(true)
			cancel()
		})
		defer timer.Stop()
	}
	defer func() {
		if err != nil && silent.Load() {
			err = fmt.Errorf("nothing from the server for %v: %w", c.idle, os.ErrDeadlineExceeded)
		}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, retry.Permanent(err)
	}
	for k, v := range c.header {
		req.Header[k] = append([]string(nil), v...)
	}
	if length >= 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+length-1))
		req.Header.Set("Accept-Encoding", "identity")
	}
	hc := c.http
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if err := retry.ResponseError(resp); err != nil {
		return nil, nil, err
	}
	skip := int64(0)
	switch {
	case resp.StatusCode == http.StatusOK:
		if length >= 0 {
			skip = off // a server that sends the whole file
		}
	case resp.StatusCode == http.StatusPartialContent && length >= 0:
	default:
		return nil, nil, retry.Permanent(&StatusError{StatusCode: resp.StatusCode, Status: resp.Status})
	}
	body := io.Reader(resp.Body)
	if timer != nil {
		body = readFunc(func(p []byte) (int, error) {
			timer.Reset(c.idle)
			return resp.Body.Read(p)
		})
	}
	if skip > 0 {
		if _, err := io.CopyN(io.Discard, body, skip); err != nil {
			return nil, nil, noEOF(err)
		}
	}
	if length >= 0 {
		body = io.LimitReader(body, length)
	}
	data, err = io.ReadAll(io.LimitReader(body, max+1))
	switch {
	case err != nil:
		return nil, nil, noEOF(err)
	case int64(len(data)) > max:
		return nil, nil, retry.Permanent(ErrTooLarge)
	case length >= 0 && int64(len(data)) < length:
		return nil, nil, io.ErrUnexpectedEOF
	}
	return data, resp.Request.URL, nil
}

type readFunc func(p []byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

func noEOF(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// decrypt undoes AES-128 in CBC mode with PKCS #7 padding, in place
// (RFC 8216, section 4.3.2.4). The IV that a key tag leaves out is the
// segment's number.
func decrypt(data, key []byte, iv []byte, seq int64) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil || len(key) != 16 {
		return nil, fmt.Errorf("%w: a key of %d bytes", ErrFormat, len(key))
	}
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("%w: an encrypted segment of %d bytes", ErrFormat, len(data))
	}
	if iv == nil {
		iv = make([]byte, 16)
		binary.BigEndian.PutUint64(iv[8:], uint64(seq))
	}
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(data, data)
	n := int(data[len(data)-1])
	if n < 1 || n > aes.BlockSize {
		return nil, fmt.Errorf("%w: a segment that the key does not open", ErrFormat)
	}
	return data[:len(data)-n], nil
}
