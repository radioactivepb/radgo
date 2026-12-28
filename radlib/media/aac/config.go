package aac

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// The object types, the kinds of AAC.
const (
	typeMain = 1
	typeLC   = 2
	typeLTP  = 4
	typeSBR  = 5
	typePS   = 29
)

// config is an AudioSpecificConfig.
type config struct {
	object int
	index  int // of the tables for the sample rate
	rate   int // of the core
	// sbr and ps say whether the stream has these parts: 1 for yes, 0 for
	// no, -1 when the setup data does not say.
	sbr, ps int
	outRate int // with SBR, 0 if it is not stated
	layout  channelLayout
}

// channelLayout says which elements the packets have. It has no elements
// when the first packet has to say.
type channelLayout struct {
	elements []element
	channels int
	speakers audio.Layout // 0 if they are not known
}

// element is a part of a packet with one or two channels, and out the places
// of these in a frame.
type element struct {
	kind int
	tag  int // -1 for any
	out  [2]int
}

// The kinds of elements.
const (
	single   = 0
	pair     = 1
	coupling = 2
	lfe      = 3
	data     = 4
	program  = 5
	fill     = 6
	stop     = 7
)

func readRate(r *bitReader) int {
	i := r.read(4)
	if i == 15 {
		return r.read(24)
	}
	if i < len(rates) {
		return rates[i]
	}
	return 0
}

// rateIndex returns the index of the tables for a rate that has none of its
// own.
func rateIndex(rate int) int {
	for i, from := range [...]int{92017, 75132, 55426, 46009, 37566, 27713, 23004, 18783, 13856, 11502, 9391, 7350} {
		if rate >= from {
			return i
		}
	}
	return 12
}

// maxRate is the highest sample rate that is taken.
const maxRate = 192000

func readObject(r *bitReader) int {
	t := r.read(5)
	if t == 31 {
		t = 32 + r.read(6)
	}
	return t
}

// parseConfig reads an AudioSpecificConfig.
func parseConfig(b []byte) (config, error) {
	var buf []byte
	r := newBitReader(b, &buf)
	c := config{sbr: -1, ps: -1}
	c.object, c.rate = readObject(&r), readRate(&r)
	channels := r.read(4)
	if c.object == typeSBR || c.object == typePS {
		c.sbr = 1
		if c.object == typePS {
			c.ps = 1
		}
		c.outRate, c.object = readRate(&r), readObject(&r)
	}
	switch {
	case len(b) < 2 || r.over():
		return c, fmt.Errorf("%w: setup data of %d bytes", ErrFormat, len(b))
	case c.object == 0:
		return c, fmt.Errorf("%w: no object type", ErrFormat)
	case c.object != typeLC:
		return c, fmt.Errorf("%w: object type %d", ErrUnsupported, c.object)
	}
	if err := c.setRate(); err != nil {
		return c, err
	}
	if r.bit() {
		return c, fmt.Errorf("%w: frames of 960 samples", ErrUnsupported)
	}
	if r.bit() {
		r.skip(14) // the delay of a core coder
	}
	r.skip(1) // extensionFlag
	var err error
	if channels == 0 {
		c.layout, err = readProgram(&r, nil)
		if err == nil && r.over() {
			err = fmt.Errorf("%w: setup data ends in the channels", ErrFormat)
		}
	} else {
		c.layout, err = standardLayout(channels)
	}
	if err != nil {
		return c, err
	}
	// A way to say that there is SBR that older decoders overlook.
	if c.sbr < 0 && r.left() >= 16 && r.read(11) == 0x2b7 && readObject(&r) == typeSBR {
		c.sbr = r.read(1)
		if c.sbr == 1 {
			c.outRate = readRate(&r)
			if r.left() >= 12 && r.read(11) == 0x548 {
				c.ps = r.read(1)
			}
		}
	}
	return c, nil
}

func (c *config) setRate() error {
	if c.rate < 1000 || c.rate > maxRate {
		return fmt.Errorf("%w: sample rate %d", ErrFormat, c.rate)
	}
	c.index = rateIndex(c.rate)
	return nil
}

// standardLayout returns the layout with a number.
func standardLayout(n int) (channelLayout, error) {
	const (
		l, r, c, sub = audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.LowFrequency
		bl, br, bc   = audio.BackLeft, audio.BackRight, audio.BackCenter
		sl, sr       = audio.SideLeft, audio.SideRight
		tl, tr       = audio.TopFrontLeft, audio.TopFrontRight
	)
	switch n {
	case 1:
		return speakers(c), nil
	case 2:
		return speakers(l | r), nil
	case 3:
		return speakers(c, l|r), nil
	case 4:
		return speakers(c, l|r, bc), nil
	case 5:
		return speakers(c, l|r, bl|br), nil
	case 6:
		return speakers(c, l|r, bl|br, sub), nil
	case 7:
		// The standard has a second pair in front here, but encoders mean
		// the usual 7.1.
		return speakers(c, l|r, sl|sr, bl|br, sub), nil
	case 11:
		return speakers(c, l|r, sl|sr, bc, sub), nil
	case 12:
		return speakers(c, l|r, sl|sr, bl|br, sub), nil
	case 14:
		return speakers(c, l|r, bl|br, sub, tl|tr), nil
	}
	return channelLayout{}, fmt.Errorf("%w: channel configuration %d", ErrUnsupported, n)
}

// speakers makes the layout whose elements, in turn, have these speakers.
func speakers(of ...audio.Layout) channelLayout {
	var l channelLayout
	for _, s := range of {
		l.speakers |= s
	}
	l.channels = l.speakers.Channels()
	place := func(s audio.Layout) int { return (l.speakers & (s - 1)).Channels() }
	for _, s := range of {
		e := element{kind: single, tag: -1}
		low := s & -s
		e.out[0] = place(low)
		switch {
		case s == audio.LowFrequency:
			e.kind = lfe
		case s != low:
			e.kind = pair
			e.out[1] = place(s &^ low)
		}
		l.elements = append(l.elements, e)
	}
	return l
}

// maxChannels is the most channels a program config element is taken with.
const maxChannels = 16

// readProgram reads a program config element, which names the elements and
// where their speakers are. config gets the object type and sample rate that
// it states, if it is not nil.
func readProgram(r *bitReader, c *config) (channelLayout, error) {
	start := r.pos
	r.skip(4) // the tag
	object, index := r.read(2)+1, r.read(4)
	if c != nil && index < len(rates) {
		c.object, c.rate = object, rates[index]
	}
	var counts [3]int
	for i := range counts {
		counts[i] = r.read(4)
	}
	subs, notes, couplings := r.read(2), r.read(3), r.read(4)
	for _, n := range [...]int{4, 4, 3} { // mixdown
		if r.bit() {
			r.skip(n)
		}
	}
	var l channelLayout
	var groups [3][]element
	for i, n := range counts {
		for range n {
			e := element{kind: r.read(1)}
			e.tag = r.read(4)
			groups[i] = append(groups[i], e)
		}
	}
	var low []element
	for range subs {
		low = append(low, element{kind: lfe, tag: r.read(4)})
	}
	r.skip(4*notes + 5*couplings)
	r.pos = start + (r.pos-start+7)&^7
	if align := r.end & 7; align != 0 && c == nil {
		// Never: the end is that of whole bytes.
		return l, errEnd
	}
	r.skip(8 * r.read(8)) // a comment
	l.place(groups, low)
	if l.channels == 0 || l.channels > maxChannels {
		return l, fmt.Errorf("%w: %d channels", ErrUnsupported, l.channels)
	}
	return l, nil
}

// place finds the speakers of elements in front, at the side and in the
// back, and of those for low frequencies. If they do not fit, the channels
// are in the order of the elements.
func (l *channelLayout) place(groups [3][]element, low []element) {
	want := [3][3]audio.Layout{ // for one in the middle, and for pairs from the outside in
		{audio.FrontCenter, audio.Stereo, audio.FrontLeftOfCenter | audio.FrontRightOfCenter},
		{0, audio.SideLeft | audio.SideRight, 0},
		{audio.BackCenter, audio.BackLeft | audio.BackRight, 0},
	}
	fits := len(low) <= 1
	var of []audio.Layout
	for i, g := range groups {
		pairs := 0
		for _, e := range g {
			pairs += e.kind
		}
		for _, e := range g {
			s := audio.Layout(0)
			if e.kind == single {
				s = want[i][0]
				want[i][0] = 0
			} else if pairs < len(want[i]) {
				s = want[i][pairs]
				pairs--
			}
			fits = fits && s != 0
			of = append(of, s)
		}
		l.elements = append(l.elements, g...)
	}
	for range low {
		of = append(of, audio.LowFrequency)
	}
	l.elements = append(l.elements, low...)
	if fits {
		tags := l.elements
		*l = speakers(of...)
		for i := range l.elements {
			l.elements[i].tag = tags[i].tag
		}
		return
	}
	for i := range l.elements {
		e := &l.elements[i]
		e.out[0], l.channels = l.channels, l.channels+1
		if e.kind == pair {
			e.out[1], l.channels = l.channels, l.channels+1
		}
	}
}
