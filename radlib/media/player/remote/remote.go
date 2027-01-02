// Package remote opens a video or sound on a web server for media/player: a
// file, or a stream of the HTTP Live Streaming (.m3u8) or MPEG-DASH (.mpd) kind.
//
//	p, err := remote.Open(ctx, "https://example.org/film.mp4", nil)
//	if err != nil { ... }
//	defer p.Close()
//	p.Play()
//
// It is a package of its own so that programs that play only files don't carry
// an HTTP client.
//
// A file is read in parts, as it is played, and can seek if the server gives
// parts (most do); otherwise it is read once from its start to its end. A live
// stream can go back as far as its server lets it: see the Player's Window.
//
// The picture of an MPEG-DASH stream changes its quality with the speed of the
// connection, and where a manifest offers several codecs, one is taken that this
// computer can decode. Its subtitles, if it isn't live, come into the player's
// Tracks a moment after it has opened. See media/dash for what is read of both, and for the
// patents that companies claim on it.
//
// # Status
//
// Experimental: new in 1.3.
package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/redact"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/dash"
	"git.radon.win/radon/radgo/radlib/media/hls"
	"git.radon.win/radon/radgo/radlib/media/player"
	"git.radon.win/radon/radgo/radlib/net/download"
)

// ErrScheme is matched by the error for an address that is neither http nor
// https.
var ErrScheme = errors.New("remote: not a web address")

// Options are for Open. A nil *Options means all defaults.
type Options struct {
	// Player is for the player. Its ReadAhead of 0 means 20 seconds here,
	// and its Closer is closed too.
	Player *player.Options

	// Client makes the requests; nil means http.DefaultClient. Header has
	// fields to send with each of them, to every host that a stream names.
	Client *http.Client
	Header http.Header

	// HLS is for streams: which quality and language to take. Its Client
	// and Header, if not set, are those above.
	HLS *hls.Options
	// DASH is the same for MPEG-DASH streams. Its Playable, if not set, is
	// whether the player has a decoder.
	//
	// Experimental: new in 1.5.
	DASH *dash.Options
}

// How a file is read: 6 MiB ahead, and as much for a second place.
const (
	block  = 1 << 20
	ahead  = 6
	blocks = 2*ahead + 4
)

// Open opens what is at a web address. ctx bounds the opening only.
func Open(ctx context.Context, rawURL string, o *Options) (*player.Player, error) {
	if o == nil {
		o = &Options{}
	}
	u, err := redact.Parse(rawURL) // whose errors have no password
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrScheme, err)
	}
	if s := strings.ToLower(u.Scheme); s != "http" && s != "https" || u.Host == "" {
		return nil, fmt.Errorf("%w: %q", ErrScheme, u.Redacted())
	}
	var po player.Options
	if o.Player != nil {
		po = *o.Player
	}
	if po.ReadAhead == 0 {
		po.ReadAhead = 20 * time.Second
	}
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".m3u8", ".m3u":
		return openStream(ctx, rawURL, o, &po)
	case ".mpd":
		return openDASH(ctx, rawURL, o, &po)
	}
	r, err := download.NewReader(ctx, rawURL, &download.ReaderOptions{
		Client: o.Client, Header: o.Header, BlockSize: block, CacheBlocks: blocks, ReadAhead: ahead,
	})
	if errors.Is(err, download.ErrNoRange) {
		return openOnce(ctx, rawURL, o, &po)
	}
	if err != nil {
		return nil, err
	}
	// Some addresses don't say that they are a playlist or a manifest.
	head := make([]byte, 2048)
	n, err := r.ReadAtContext(ctx, head, 0)
	if err != nil && err != io.EOF {
		r.Close()
		return nil, err
	}
	if playlist(head[:n]) {
		r.Close()
		return openStream(ctx, rawURL, o, &po)
	}
	if manifest(head[:n]) {
		r.Close()
		return openDASH(ctx, rawURL, o, &po)
	}
	return finish(ctx, r, &po, func() (*player.Player, error) { return player.Open(r, &po) })
}

// manifest reports whether head is the start of an MPEG-DASH manifest: XML,
// whose first element may come after comments.
func manifest(head []byte) bool {
	head = bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")), " \t\r\n")
	return bytes.HasPrefix(head, []byte("<")) && bytes.Contains(head, []byte("<MPD"))
}

func playlist(head []byte) bool {
	return bytes.HasPrefix(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")), []byte("#EXTM3U"))
}

func openStream(ctx context.Context, rawURL string, o *Options, po *player.Options) (*player.Player, error) {
	var ho hls.Options
	if o.HLS != nil {
		ho = *o.HLS
	}
	if ho.Client == nil {
		ho.Client = o.Client
	}
	if ho.Header == nil {
		ho.Header = o.Header
	}
	r, err := hls.Open(ctx, rawURL, &ho)
	if err != nil {
		return nil, err
	}
	var d media.Demuxer = r
	if !r.Live() {
		// A stream that is whole plays as a file does.
		d = struct{ file }{r}
	}
	return finish(ctx, r, po, func() (*player.Player, error) { return player.New(d, po) })
}

// file is what a stream that has ended is, to the player.
type file interface {
	media.Demuxer
	media.Seeker
	Duration() time.Duration
}

// openOnce plays the answer to one request as it comes.
func openOnce(ctx context.Context, rawURL string, o *Options, po *player.Options) (*player.Player, error) {
	life, end := context.WithCancel(context.Background()) // of the request
	stop := context.AfterFunc(ctx, end)
	req, err := http.NewRequestWithContext(life, http.MethodGet, rawURL, nil)
	if err != nil {
		end()
		return nil, err
	}
	for k, v := range o.Header {
		req.Header[k] = v
	}
	c := o.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		end()
		return nil, err
	}
	b := &body{resp.Body, end}
	if !stop() {
		b.Close()
		return nil, ctx.Err()
	}
	if resp.StatusCode != http.StatusOK {
		b.Close()
		return nil, fmt.Errorf("remote: the server answers %s", resp.Status)
	}
	return finish(ctx, b, po, func() (*player.Player, error) { return player.Open(b, po) })
}

// body is an answer whose reading Close ends.
type body struct {
	io.ReadCloser
	end func()
}

func (b *body) Close() error {
	b.end()
	return b.ReadCloser.Close()
}

// finish has the player opened on c, which it closes from then on. If that
// fails, or if ctx ends before, c is closed.
func finish(ctx context.Context, c io.Closer, po *player.Options, open func() (*player.Player, error)) (*player.Player, error) {
	both := &closers{c: c}
	own := po.Closer
	po.Closer = both
	stop := context.AfterFunc(ctx, func() { c.Close() }) // ends a read
	p, err := open()
	if !stop() {
		if err == nil {
			p.Close()
		}
		return nil, ctx.Err()
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	both.own = own
	return p, nil
}

type closers struct{ c, own io.Closer }

func (c *closers) Close() error {
	err := c.c.Close()
	if c.own != nil {
		err = errors.Join(err, c.own.Close())
	}
	return err
}
