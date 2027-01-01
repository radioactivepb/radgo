package subtitle

import (
	"fmt"
	"image"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// Screen is what picture subtitles (PGS of Blu-ray discs, VobSub of DVDs,
// those of DVB television) show from a time on. It takes the place of the Screen before it.
//
// Experimental: new in 1.3.
type Screen struct {
	Start time.Duration
	// End is when the pictures go away; 0 if nothing says, and then they
	// stay until the next Screen.
	End time.Duration
	// Width and Height are of the frame that positions are in, which need
	// not be the size of the video: scale the pictures with it.
	Width, Height int
	// Pictures is what to show; none clears the screen.
	Pictures []Picture
}

// Picture is one picture of a Screen.
//
// Experimental: new in 1.3.
type Picture struct {
	X, Y  int // its place in the Screen's frame
	Image *image.NRGBA
	// Forced marks a picture to be shown even with subtitles off.
	Forced bool
}

// Limits of picture subtitles: no side of a picture is longer than maxSide,
// and no Screen has more pixels than maxPixels.
const (
	maxSide   = 4096
	maxPixels = 4096 * 2304
)

// PictureDecoder turns the packets of one track of picture subtitles into
// Screens.
//
// Experimental: new in 1.3.
type PictureDecoder struct {
	timescale int64
	pgs       *pgs    // one of the three
	vob       *vobsub // is set
	dvb       *dvb
}

// NewPictureDecoder returns a PictureDecoder for a subtitle track of codec
// "pgs", "vobsub" or "dvb_subtitle". For other codecs the error matches
// media.ErrUnsupported: text subtitles go to NewDecoder.
//
// Experimental: new in 1.3.
func NewPictureDecoder(t media.Track) (*PictureDecoder, error) {
	if t.Timescale <= 0 {
		return nil, fmt.Errorf("%w: track without a time base", ErrFormat)
	}
	if len(t.CodecPrivate) > maxHeader {
		return nil, fmt.Errorf("%w: track setup of %d bytes", ErrTooLarge, len(t.CodecPrivate))
	}
	d := &PictureDecoder{timescale: t.Timescale}
	switch t.Codec {
	case media.CodecPGS, "S_HDMV/PGS":
		d.pgs = &pgs{}
	case media.CodecVobSub, "S_VOBSUB":
		d.vob = newVobSub(t)
	case media.CodecDVBSub, "S_DVBSUB":
		d.dvb = newDVB(t.CodecPrivate)
	default:
		return nil, fmt.Errorf("subtitle: codec %q: %w", t.Codec, media.ErrUnsupported)
	}
	return d, nil
}

// Decode takes the next packet of the track and returns the Screens that are
// now complete: none, or one.
func (d *PictureDecoder) Decode(p media.Packet) ([]Screen, error) {
	if len(p.Data) > maxPacket*4 {
		return nil, fmt.Errorf("%w: packet of %d bytes", ErrTooLarge, len(p.Data))
	}
	start := media.ToDuration(p.PTS, d.timescale)
	if d.pgs != nil {
		return d.pgs.decode(p.Data, start)
	}
	if d.dvb != nil {
		return d.dvb.decode(p.Data, start)
	}
	s, ok, err := d.vob.decode(p.Data, start)
	if !ok || err != nil {
		return nil, err
	}
	if s.End == 0 && p.Duration > 0 {
		s.End = media.ToDuration(p.PTS+p.Duration, d.timescale)
	}
	return []Screen{s}, nil
}

// Reset forgets what was taken from earlier packets. Call it after a seek.
func (d *PictureDecoder) Reset() {
	if d.pgs != nil {
		*d.pgs = pgs{}
	}
	if d.dvb != nil {
		d.dvb.reset()
	}
}

// yuv converts limited range YCbCr, with the matrix of HD or of SD video.
func yuv(y, cb, cr byte, hd bool) (r, g, b byte) {
	// In 1/65536.
	rv, gu, gv, bu := 104597, 25675, 53279, 132201 // BT.601
	if hd {
		rv, gu, gv, bu = 117489, 13975, 34925, 138438 // BT.709
	}
	c := 76309 * (int(y) - 16)
	u, v := int(cb)-128, int(cr)-128
	clip := func(x int) byte { return byte(min(max((x+32768)>>16, 0), 255)) }
	return clip(c + rv*v), clip(c - gu*u - gv*v), clip(c + bu*u)
}
