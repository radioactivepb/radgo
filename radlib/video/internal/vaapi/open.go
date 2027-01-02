//go:build linux && (amd64 || arm64)

package vaapi

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
)

var (
	// ErrUnsupported is wrapped by the errors for videos that this
	// computer's drivers don't decode.
	ErrUnsupported = errs.Unsupported("va-api: unsupported")
	// ErrTooLarge is wrapped by the errors for pictures of more than
	// Options.MaxPixels.
	ErrTooLarge = errors.New("va-api: too large")
	// ErrData is wrapped by the errors for damaged packets.
	ErrData = errors.New("va-api: damaged video")
	// ErrLost is wrapped by the errors after which the decoder is of no more
	// use.
	ErrLost = errors.New("va-api: the decoder is lost")
)

// Options are for [Open]. The zero value is good.
type Options struct {
	// Nodes are the devices to try, in place of the computer's.
	Nodes []string
	// Log gets what the driver and libva print.
	Log func(string)
	// KeepOnCard leaves the samples of frames on the card until Frame.Load,
	// if the card is the one that draws.
	KeepOnCard bool
	// MaxPixels, if above zero, is the largest area of a picture.
	MaxPixels int
}

const memorySize = 16 << 30 // address space, not memory: frames of 8K take 100 MB each

// Nobody waits long for a helper or a card that hangs.
const (
	openTimeout    = 30 * time.Second // the driver may load its firmware first
	batchTimeout   = 5 * time.Second
	pictureTimeout = 10 * time.Second // for the card to decode a picture
)

// limits are how long the decoder waits before it gives up.
type limits struct{ batch, picture time.Duration }

var cardLimits = limits{batchTimeout, pictureTimeout} // tests change it

// run runs the batch, which copies or makes ready n bytes. The helper is ended
// when it takes too long. 100 MB a second is slower than any of it.
func (d *Decoder) run(n int) error {
	d.b.Timeout = d.lim.batch + time.Duration(n)*10*time.Nanosecond
	return d.b.Run()
}

// Open returns a decoder for a track of H.264, H.265, VP9 or AV1.
func Open(t media.Track, o Options) (*Decoder, error) {
	if c, err := newCodec(t); err != nil {
		return nil, err
	} else if s, certain := c.stream(); s.profiles[0] == 0 {
		return nil, fmt.Errorf("%w: no profile of VA-API has this video", ErrUnsupported)
	} else if limit := o.MaxPixels; certain && limit > 0 && int64(s.size.X)*int64(s.size.Y) > int64(limit) {
		return nil, fmt.Errorf("%w: %d x %d", ErrTooLarge, s.size.X, s.size.Y)
	}
	nodes := o.Nodes
	if nodes == nil {
		nodes = renderNodes()
	}
	var errs []error
	// Each card has a driver of its own, and so gets a helper of its own.
	for _, n := range nodes {
		d, err := openNode(t, o, n)
		if err == nil {
			return d, nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", filepath.Base(n), err))
	}
	if len(errs) == 0 {
		return nil, fmt.Errorf("%w: no graphics card", ErrUnsupported)
	}
	return nil, errors.Join(errs...)
}

// renderNodes returns the cards' devices, the one that draws first.
func renderNodes() []string {
	if vidframe.VideoNodes != nil {
		return vidframe.VideoNodes
	}
	nodes, _ := filepath.Glob("/dev/dri/renderD*")
	slices.Sort(nodes)
	if on := vidframe.DrawsOn.Load(); on != nil {
		slices.SortStableFunc(nodes, func(a, b string) int {
			return int(one(nodeNumber(b) == on.Node)) - int(one(nodeNumber(a) == on.Node))
		})
	}
	return nodes
}

// nodeNumber returns the number that the kernel has for a device, or 0.
func nodeNumber(path string) uint64 {
	var st syscall.Stat_t
	if syscall.Stat(path, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFCHR {
		return 0
	}
	return uint64(st.Rdev)
}

func openNode(t media.Track, o Options, node string) (*Decoder, error) {
	c, err := newCodec(t)
	if err != nil {
		return nil, err
	}
	d := &Decoder{o: o, track: t, codec: c, node: nodeNumber(node), frames: map[uint64]*frame{}}
	if err := d.open(node); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

func (d *Decoder) open(node string) error {
	f, err := os.OpenFile(node, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close() // the helper has its own descriptor of it
	p, err := chelper.Start(chelper.Options{Memory: memorySize, Log: d.o.Log})
	if err != nil {
		return err
	}
	d.p, d.b, d.lim = p, p.NewBatch(), limits{openTimeout, pictureTimeout}
	d.pool = &pool{p: p}
	lib, err := p.Open("libva.so.2")
	if err != nil {
		return fmt.Errorf("%w: libva isn't installed: %w", ErrUnsupported, err)
	}
	if err := d.va.find(lib); err != nil {
		return err
	}
	drm, err := p.Open("libva-drm.so.2")
	if err != nil {
		return fmt.Errorf("%w: libva-drm isn't installed: %w", ErrUnsupported, err)
	}
	get, err := drm.Funcs("vaGetDisplayDRM")
	if err != nil {
		return err
	}
	fd, err := p.GiveFD(int(f.Fd()))
	if err != nil {
		return err
	}
	b := d.b
	display := b.Call(get[0], fd)
	if err := d.run(0); err != nil {
		return err
	}
	if d.display = display.Uint64(); d.display == 0 {
		return fmt.Errorf("%w: not a device for VA-API", ErrUnsupported)
	}
	b.Reset()
	c := calls{b: b}
	vp, _ := chelper.New[[2]int32](b) // the version
	c.call(d.va.Initialize, d.display, uint64(vp), uint64(vp)+4)
	if err := d.run(0); err != nil {
		return err
	}
	if err := c.err(); err != nil {
		return fmt.Errorf("%w: no driver for VA-API: %w", ErrUnsupported, err)
	}
	if err := d.readName(lib); err != nil {
		return err
	}
	s, certain := d.codec.stream()
	if certain {
		// Whatever the driver may refuse, it should do now.
		err = d.newSession(&s)
	} else {
		_, err = d.newConfig(&s)
	}
	if err != nil {
		return d.problem(err)
	}
	d.lim = cardLimits
	return nil
}

// readName asks the driver what it is.
func (d *Decoder) readName(lib *chelper.Library) error {
	f, err := lib.Funcs("strncpy") // of the C library, which libva needs itself
	if err != nil {
		return err
	}
	b := d.b
	b.Reset()
	r := b.Call(d.va.QueryVendorString, d.display)
	if err := d.run(0); err != nil {
		return err
	}
	if d.name = "VA-API"; r.Uint64() == 0 {
		return nil
	}
	p, text := chelper.Slice[byte](b, 256)
	b.Call(f[0], uint64(p), r.Uint64(), uint64(len(text)-1))
	if err := d.run(0); err != nil {
		return err
	}
	s, _, _ := strings.Cut(string(text), "\x00")
	if s = cardName(s); s != "" {
		d.name = s
	}
	return nil
}

// cardName makes a short name of what drivers say of themselves, such as "Mesa
// Gallium driver 24.0.5 for AMD Radeon RX 580 Series (radeonsi, ...)" and "Intel
// iHD driver for Intel(R) Gen Graphics - 24.1.0 ()".
func cardName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r == '�' {
			return -1
		}
		return r
	}, s)
	if _, card, ok := strings.Cut(s, " for "); ok && strings.HasPrefix(s, "Mesa") {
		s = card
	}
	s, _, _ = strings.Cut(s, " - ")
	s, _, _ = strings.Cut(s, " (")
	return strings.TrimSpace(s)
}
