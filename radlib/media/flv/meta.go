package flv

import (
	"encoding/binary"
	"math"
	"slices"
)

// metadata is what of the onMetaData script is used.
type metadata struct {
	duration, width, height, frameRate float64
	title                              string
	// The list of key frames that some programs add: when, in seconds, and
	// where in the file.
	times, places []float64
}

// amf reads values of the Action Message Format, version 0.
type amf struct {
	b     []byte
	depth int
	ok    bool
}

func (a *amf) take(n int) []byte {
	if n < 0 || n > len(a.b) {
		a.ok, a.b = false, nil
		return nil
	}
	v := a.b[:n]
	a.b = a.b[n:]
	return v
}

func (a *amf) byte() byte {
	if v := a.take(1); v != nil {
		return v[0]
	}
	return 0
}

func (a *amf) number() float64 {
	if v := a.take(8); v != nil {
		return math.Float64frombits(binary.BigEndian.Uint64(v))
	}
	return 0
}

func (a *amf) text(long bool) string {
	n := 0
	if long {
		if v := a.take(4); v != nil {
			n = int(binary.BigEndian.Uint32(v))
		}
	} else if v := a.take(2); v != nil {
		n = int(binary.BigEndian.Uint16(v))
	}
	return string(a.take(n))
}

// object calls fn for each member until the end marker.
func (a *amf) object(fn func(name string)) {
	for a.ok && len(a.b) > 0 {
		name := a.text(false)
		if name == "" && len(a.b) > 0 && a.b[0] == 9 {
			a.take(1)
			return
		}
		fn(name)
	}
}

// value reads one value of any type, and returns it if it is a number, a
// string or an array of numbers.
func (a *amf) value() (number float64, str string, list []float64) {
	a.depth++
	defer func() { a.depth-- }()
	if a.depth > 16 {
		a.ok, a.b = false, nil
		return
	}
	switch a.byte() {
	case 0:
		number = a.number()
	case 1:
		number = float64(a.byte())
	case 2:
		str = a.text(false)
	case 3:
		a.object(func(string) { a.value() })
	case 5, 6:
	case 7:
		a.take(2)
	case 8:
		a.take(4) // the count, which the end marker makes needless
		a.object(func(string) { a.value() })
	case 10:
		v := a.take(4)
		if v == nil {
			return
		}
		n := int(min(binary.BigEndian.Uint32(v), maxIndex))
		list = make([]float64, 0, min(n, len(a.b)/9))
		for i := 0; i < n && a.ok && len(a.b) > 0; i++ {
			x, _, _ := a.value()
			list = append(list, x)
		}
	case 11:
		number = a.number()
		a.take(2)
	case 12:
		str = a.text(true)
	default:
		a.ok, a.b = false, nil
	}
	return
}

// parseMetadata reads a script tag, if it is onMetaData. What could be read
// before any damage is kept.
func parseMetadata(data []byte) (m metadata, ok bool) {
	a := &amf{b: data, ok: true}
	if _, name, _ := a.value(); name != "onMetaData" {
		return m, false
	}
	switch a.byte() {
	case 8:
		a.take(4)
	case 3:
	default:
		return m, false
	}
	a.object(func(name string) {
		if name == "keyframes" && len(a.b) > 0 && a.b[0] == 3 {
			a.take(1)
			a.object(func(name string) {
				_, _, list := a.value()
				switch name {
				case "times":
					m.times = list
				case "filepositions":
					m.places = list
				}
			})
			return
		}
		x, s, _ := a.value()
		switch name {
		case "duration":
			m.duration = x
		case "width":
			m.width = x
		case "height":
			m.height = x
		case "framerate":
			m.frameRate = x
		case "title":
			m.title = s
		}
	})
	if !slices.IsSorted(m.times) || len(m.times) != len(m.places) {
		m.times, m.places = nil, nil
	}
	return m, true
}
