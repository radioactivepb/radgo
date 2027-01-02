package hls

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	maxPlaylist   = 8 << 20
	maxLine       = 64 << 10
	maxSegments   = 100000
	maxVariants   = 1000
	maxRenditions = 1000
	maxAddresses  = 64 << 20 // bytes of a playlist's addresses made absolute
)

// Variant is one of the versions of a stream that a master playlist offers,
// which differ in size and bit rate.
type Variant struct {
	Bandwidth        int64 // peak bits per second
	AverageBandwidth int64 // 0 if not given
	Width, Height    int   // 0 if not given
	FrameRate        float64
	Codecs           string // as RFC 6381 names them, such as "avc1.64001f,mp4a.40.2"
	Audio, Subtitles string // the groups of renditions that go with it
	URL              string // its media playlist
}

// Rendition is another track of a stream: sound in another language, or
// subtitles.
type Rendition struct {
	Type       string // "AUDIO", "SUBTITLES", "VIDEO" or "CLOSED-CAPTIONS"
	Group      string
	Name       string
	Language   string
	Default    bool
	Autoselect bool
	Forced     bool
	URL        string // its media playlist; "" if it is inside the variant
}

// playlist is a master playlist (variants) or a media playlist (segments).
type playlist struct {
	variants   []Variant
	renditions []Rendition

	segments []segment
	target   time.Duration
	ended    bool
	keeps    bool // an EVENT playlist, which only grows
}

type segment struct {
	seq           int64
	url           string
	start, dur    time.Duration // start counts from the first segment listed
	off, length   int64         // the bytes of url; length -1: all of it
	discontinuity int           // grows where the times or the tracks may change
	init          *initSection  // fragmented MP4's header
	key           *keyInfo      // nil: not encrypted
}

type initSection struct {
	url         string
	off, length int64
	key         *keyInfo
}

type keyInfo struct {
	url    string
	iv     []byte // nil: the segment's number
	refuse bool   // a method that needs DRM
}

// same reports whether k and o open the same.
func (k *keyInfo) same(o *keyInfo) bool {
	if k == nil || o == nil {
		return k == o
	}
	return k.url == o.url && k.refuse == o.refuse && bytes.Equal(k.iv, o.iv)
}

// attributes reads the NAME=VALUE list of a tag.
func attributes(s string) map[string]string {
	m := map[string]string{}
	for s != "" && len(m) < 64 {
		name, rest, ok := strings.Cut(s, "=")
		if !ok {
			break
		}
		var value string
		if strings.HasPrefix(rest, `"`) {
			value, rest, _ = strings.Cut(rest[1:], `"`)
			_, rest, _ = strings.Cut(rest, ",")
		} else {
			value, rest, _ = strings.Cut(rest, ",")
		}
		m[strings.TrimSpace(name)] = value
		s = rest
	}
	return m
}

// resolve makes ref absolute. Only web addresses are followed: a playlist
// from a server must not name files of this machine.
func resolve(base *url.URL, ref string) (string, error) {
	u, err := base.Parse(ref)
	if err != nil {
		return "", fmt.Errorf("%w: an address that cannot be read", ErrFormat)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%w: an address of scheme %q", ErrFormat, u.Scheme)
	}
	return u.String(), nil
}

// byteRange reads "length[@offset]"; off is -1 where there is none.
func byteRange(s string) (off, length int64, err error) {
	l, o, has := strings.Cut(s, "@")
	length, err = strconv.ParseInt(l, 10, 64)
	off = -1
	if err == nil && has {
		off, err = strconv.ParseInt(o, 10, 64)
		if off < 0 {
			err = strconv.ErrRange
		}
	}
	if err != nil || length <= 0 || length > 1<<50 || off > 1<<50 {
		return 0, 0, fmt.Errorf("%w: byte range %.40q", ErrFormat, s)
	}
	return off, length, nil
}

// parsePlaylist reads an M3U8 playlist (RFC 8216) that was found at base.
func parsePlaylist(r io.Reader, base *url.URL) (*playlist, error) {
	lim := &io.LimitedReader{R: r, N: maxPlaylist + 1}
	sc := bufio.NewScanner(lim)
	sc.Buffer(make([]byte, 4096), maxLine)
	p := &playlist{}
	var (
		first    = true
		seq      int64
		disc     int
		start    time.Duration
		key      *keyInfo
		initial  *initSection
		variant  *Variant
		dur      = time.Duration(-1)
		rangeOff = int64(-1)
		rangeLen = int64(-1)
		nextByte = map[string]int64{}
		left     = maxAddresses
	)
	// A playlist's own address can be very long, and every segment gets it.
	resolve := func(ref string) (string, error) {
		u, err := resolve(base, ref)
		if err != nil {
			return "", err
		}
		if left -= len(u); left < 0 {
			return "", fmt.Errorf("%w: addresses", ErrTooLarge)
		}
		return u, nil
	}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if first {
			line = strings.TrimPrefix(line, "\ufeff")
			if line != "#EXTM3U" {
				return nil, fmt.Errorf("%w: not a playlist", ErrFormat)
			}
			first = false
			continue
		}
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "#") {
			u, err := resolve(line)
			if err != nil {
				return nil, err
			}
			switch {
			case variant != nil:
				variant.URL = u
				if len(p.variants) >= maxVariants {
					return nil, fmt.Errorf("%w: variants", ErrTooLarge)
				}
				p.variants = append(p.variants, *variant)
				variant = nil
			case dur >= 0:
				s := segment{seq: seq, url: u, start: start, dur: dur, length: -1, discontinuity: disc, init: initial, key: key}
				if rangeLen > 0 {
					s.off, s.length = rangeOff, rangeLen
					if s.off < 0 {
						s.off = nextByte[u]
					}
					nextByte[u] = s.off + s.length
				}
				if len(p.segments) >= maxSegments {
					return nil, fmt.Errorf("%w: segments", ErrTooLarge)
				}
				p.segments = append(p.segments, s)
				seq, start, dur, rangeLen = seq+1, start+dur, -1, -1
			}
			continue
		}
		tag, value, _ := strings.Cut(line, ":")
		switch tag {
		case "#EXTINF":
			v, _, _ := strings.Cut(value, ",")
			f, err := strconv.ParseFloat(v, 64)
			if err != nil || !(f >= 0 && f <= 24*3600) {
				return nil, fmt.Errorf("%w: segment duration %.20q", ErrFormat, v)
			}
			dur = time.Duration(f * float64(time.Second))
		case "#EXT-X-TARGETDURATION":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 || n > 24*3600 {
				return nil, fmt.Errorf("%w: target duration", ErrFormat)
			}
			p.target = time.Duration(n) * time.Second
		case "#EXT-X-MEDIA-SEQUENCE":
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil || n < 0 || n > 1<<60 || len(p.segments) > 0 {
				return nil, fmt.Errorf("%w: media sequence", ErrFormat)
			}
			seq = n
		case "#EXT-X-DISCONTINUITY":
			disc++
		case "#EXT-X-PLAYLIST-TYPE":
			p.keeps = value == "EVENT"
		case "#EXT-X-ENDLIST":
			p.ended = true
		case "#EXT-X-BYTERANGE":
			var err error
			if rangeOff, rangeLen, err = byteRange(value); err != nil {
				return nil, err
			}
		case "#EXT-X-KEY":
			a := attributes(value)
			switch method := a["METHOD"]; {
			case method == "NONE":
				key = nil
			case method == "AES-128" && (a["KEYFORMAT"] == "" || a["KEYFORMAT"] == "identity"):
				u, err := resolve(a["URI"])
				if err != nil {
					return nil, err
				}
				key = &keyInfo{url: u}
				if iv := a["IV"]; iv != "" {
					b, err := hex.DecodeString(strings.TrimPrefix(strings.TrimPrefix(iv, "0x"), "0X"))
					if err != nil || len(b) != 16 {
						return nil, fmt.Errorf("%w: key IV", ErrFormat)
					}
					key.iv = b
				}
			default:
				key = &keyInfo{refuse: true}
			}
		case "#EXT-X-MAP":
			a := attributes(value)
			u, err := resolve(a["URI"])
			if err != nil {
				return nil, err
			}
			initial = &initSection{url: u, length: -1, key: key}
			if br := a["BYTERANGE"]; br != "" {
				off, length, err := byteRange(br)
				if err != nil {
					return nil, err
				}
				initial.off, initial.length = max(off, 0), length
			}
		case "#EXT-X-DEFINE":
			return nil, fmt.Errorf("hls: variables in playlists: %w", ErrUnsupported)
		case "#EXT-X-STREAM-INF":
			a := attributes(value)
			v := &Variant{Codecs: a["CODECS"], Audio: a["AUDIO"], Subtitles: a["SUBTITLES"]}
			v.Bandwidth, _ = strconv.ParseInt(a["BANDWIDTH"], 10, 64)
			v.AverageBandwidth, _ = strconv.ParseInt(a["AVERAGE-BANDWIDTH"], 10, 64)
			v.FrameRate, _ = strconv.ParseFloat(a["FRAME-RATE"], 64)
			if w, h, ok := strings.Cut(a["RESOLUTION"], "x"); ok {
				v.Width, _ = strconv.Atoi(w)
				v.Height, _ = strconv.Atoi(h)
			}
			variant = v
		case "#EXT-X-MEDIA":
			a := attributes(value)
			m := Rendition{
				Type: a["TYPE"], Group: a["GROUP-ID"], Name: a["NAME"], Language: a["LANGUAGE"],
				Default: a["DEFAULT"] == "YES", Autoselect: a["AUTOSELECT"] == "YES", Forced: a["FORCED"] == "YES",
			}
			if a["URI"] != "" {
				u, err := resolve(a["URI"])
				if err != nil {
					return nil, err
				}
				m.URL = u
			}
			if len(p.renditions) >= maxRenditions {
				return nil, fmt.Errorf("%w: renditions", ErrTooLarge)
			}
			p.renditions = append(p.renditions, m)
		}
	}
	if lim.N <= 0 {
		return nil, fmt.Errorf("%w: a playlist over %d bytes", ErrTooLarge, maxPlaylist)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("hls: %w", err)
	}
	if first {
		return nil, fmt.Errorf("%w: an empty playlist", ErrFormat)
	}
	return p, nil
}
