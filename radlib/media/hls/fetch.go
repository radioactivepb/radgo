package hls

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"

	"git.radon.win/radon/radgo/radlib/media/internal/webget"
)

// client fetches what the playlists name.
type client struct{ web webget.Client }

// get returns the bytes of rawURL from off, length of them (-1: all from
// the start), and the address they came from after redirects. More than max
// bytes is an error.
func (c *client) get(ctx context.Context, rawURL string, off, length, max int64) (data []byte, from *url.URL, err error) {
	a, err := c.web.Get(ctx, webget.Request{URL: rawURL, Off: off, Length: length, Max: max})
	var status *webget.StatusError
	switch {
	case errors.As(err, &status):
		return nil, nil, fmt.Errorf("hls: %w", &StatusError{StatusCode: status.StatusCode, Status: status.Status})
	case errors.Is(err, webget.ErrTooLarge):
		return nil, nil, ErrTooLarge
	case err != nil:
		return nil, nil, fmt.Errorf("hls: %w", err)
	}
	return a.Data, a.From, nil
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
