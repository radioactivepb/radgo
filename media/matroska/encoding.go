package matroska

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"sort"

	"git.radon.win/radon/radlib-go/media"
)

// TrackError is returned by Reader.ReadPacket in place of the frames of
// one block of a track that cannot be decoded, and by Reader.TrackErr.
// Err wraps media.ErrUnsupported when the track uses a ContentEncoding
// this package does not implement (bzlib or lzo1x compression,
// encryption, an encoding of another encoding), ErrFormat when the
// encoded data is damaged, and ErrTooLarge when it inflates past the
// reader's block limit. errors.Is sees through a *TrackError to Err.
//
// A TrackError does not end the stream: the block is dropped, and the
// next ReadPacket continues with the next block, so callers that only
// need other tracks can skip errors whose Track they do not use.
type TrackError struct {
	Track int // Track.ID of the affected track
	Err   error
}

func (e *TrackError) Error() string { return fmt.Sprintf("matroska: track %d: %v", e.Track, e.Err) }

// Unwrap returns e.Err.
func (e *TrackError) Unwrap() error { return e.Err }

// Content encoding scopes (ContentEncodingScope bits).
const (
	scopeFrame   = 1 // the contents of every frame
	scopePrivate = 2 // the track's CodecPrivate
	scopeNext    = 4 // the next ContentEncoding's own data (not supported)
)

// contentEncoding is one ContentEncoding of a TrackEntry.
type contentEncoding struct {
	order     uint64
	scope     uint64
	typ       uint64 // 0 compression, 1 encryption
	algo      uint64 // ContentCompAlgo: 0 zlib, 1 bzlib, 2 lzo1x, 3 header stripping
	settings  []byte // ContentCompSettings
	encrypted bool   // a ContentEncryption element is present
}

// unsupported returns why the encoding cannot be undone, or nil.
func (c *contentEncoding) unsupported() error {
	if c.scope == 0 || c.scope&^(scopeFrame|scopePrivate|scopeNext) != 0 {
		return fmt.Errorf("ContentEncodingScope %d: %w", c.scope, ErrFormat)
	}
	if c.scope&scopeNext != 0 {
		return fmt.Errorf("ContentEncodingScope 4 (encoding of the next encoding): %w", media.ErrUnsupported)
	}
	if c.typ == 1 || c.encrypted {
		return fmt.Errorf("encrypted track: %w", media.ErrUnsupported)
	}
	if c.typ != 0 {
		return fmt.Errorf("ContentEncodingType %d: %w", c.typ, media.ErrUnsupported)
	}
	switch c.algo {
	case 0, 3:
		return nil
	case 1:
		return fmt.Errorf("bzlib compression: %w", media.ErrUnsupported)
	case 2:
		return fmt.Errorf("lzo1x compression: %w", media.ErrUnsupported)
	}
	return fmt.Errorf("ContentCompAlgo %d: %w", c.algo, media.ErrUnsupported)
}

// parseEncodings reads a ContentEncodings element. It returns the
// encodings in decoding order (highest ContentEncodingOrder first, as
// RFC 9559 §5.1.4.1.31.2 requires) and the first reason the track's
// encodings cannot be undone, or nil.
func parseEncodings(d []byte) ([]contentEncoding, error) {
	var encs []contentEncoding
	err := children(d, func(id uint32, d []byte) error {
		if id != idContentEncoding {
			return nil
		}
		c := contentEncoding{scope: scopeFrame}
		hasComp := false
		err := children(d, func(id uint32, d []byte) error {
			switch id {
			case idContentEncodingOrder:
				c.order = readUint(d)
			case idContentEncodingScope:
				c.scope = readUint(d)
			case idContentEncodingType:
				c.typ = readUint(d)
			case idContentCompression:
				hasComp = true
				return children(d, func(id uint32, d []byte) error {
					switch id {
					case idContentCompAlgo:
						c.algo = readUint(d)
					case idContentCompSettings:
						c.settings = append([]byte(nil), d...)
					}
					return nil
				})
			case idContentEncryption:
				c.encrypted = true
			}
			return nil
		})
		if err != nil {
			return err
		}
		if c.typ == 0 && !hasComp && !c.encrypted {
			// ContentCompression absent: ContentCompAlgo's default, zlib.
			c.algo = 0
		}
		encs = append(encs, c)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("ContentEncodings: %w", err)
	}
	sort.SliceStable(encs, func(i, j int) bool { return encs[i].order > encs[j].order })
	for i := range encs {
		if i > 0 && encs[i].order == encs[i-1].order {
			return encs, fmt.Errorf("duplicate ContentEncodingOrder %d: %w", encs[i].order, ErrFormat)
		}
		if err := encs[i].unsupported(); err != nil {
			return encs, err
		}
	}
	return encs, nil
}

// decodeContent undoes the encodings whose scope includes the given bit,
// in order. The result holds at most limit bytes (header stripping may
// add its settings on top); a zlib stream that inflates past limit gives
// ErrTooLarge. p is not modified; the result may alias it when no
// encoding applies.
func decodeContent(p []byte, encs []contentEncoding, scope uint64, limit int64) ([]byte, error) {
	for i := range encs {
		c := &encs[i]
		if c.scope&scope == 0 {
			continue
		}
		if err := c.unsupported(); err != nil {
			return nil, err
		}
		switch c.algo {
		case 0:
			var err error
			if p, err = inflate(p, limit); err != nil {
				return nil, err
			}
		case 3:
			p = append(append(make([]byte, 0, len(c.settings)+len(p)), c.settings...), p...)
		}
	}
	return p, nil
}

// inflate decompresses a zlib stream of at most limit bytes.
func inflate(p []byte, limit int64) ([]byte, error) {
	zr, err := zlib.NewReader(bytes.NewReader(p))
	if err != nil {
		return nil, fmt.Errorf("zlib: %v: %w", err, ErrFormat)
	}
	out, err := io.ReadAll(io.LimitReader(zr, limit+1))
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			err = errors.New("truncated stream")
		}
		return nil, fmt.Errorf("zlib: %v: %w", err, ErrFormat)
	}
	if int64(len(out)) > limit {
		return nil, fmt.Errorf("zlib data inflates past %d bytes: %w", limit, ErrTooLarge)
	}
	return out, nil
}
