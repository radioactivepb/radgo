package mpeg4

import "bytes"

// What each encoder does in its own way was found by decoding streams with its
// name in them with FFmpeg, whose authors had their files.

// encoder is what the user data in the stream says of the program that wrote
// it. Some early ones read the standard in their own way, and their files only
// look right when decoded that way.
type encoder struct {
	divx, divxBuild int  // 0 if it is not DivX
	xvid            int  // build, 0 if it is not Xvid
	lavc            int  // build of FFmpeg's encoder, 0 if it is not that
	silent          bool // it doesn't say anything, as DivX 4
}

// number reads the number that s begins with.
func number(s []byte) (n int, rest []byte) {
	for len(s) > 0 && s[0] >= '0' && s[0] <= '9' && n < 1<<24 {
		n, s = 10*n+int(s[0]-'0'), s[1:]
	}
	return n, s
}

func (e *encoder) read(s []byte) {
	if s, ok := bytes.CutPrefix(s, []byte("DivX")); ok {
		// Such as DivX503b1393p or DivX501Build413.
		e.divx, s = number(s)
		s = bytes.TrimPrefix(bytes.TrimPrefix(s, []byte("Build")), []byte("b"))
		e.divxBuild, _ = number(s)
	} else if s, ok := bytes.CutPrefix(s, []byte("XviD")); ok {
		// It also says that it is DivX, for players that know only that.
		e.xvid, _ = number(s)
	} else if s, ok := bytes.CutPrefix(s, []byte("Lavc")); ok {
		// A number, or those of a version with dots between them.
		e.lavc = 0 // each key frame may say it again
		for range 3 {
			var n int
			n, s = number(s)
			e.lavc = e.lavc<<8&0xffffff + n
			if len(s) == 0 || s[0] != '.' {
				break
			}
			s = s[1:]
		}
	} else if s, ok := bytes.CutPrefix(s, []byte("FFmpeg")); ok {
		// Its first versions: FFmpeg0.4.6b4600, or with "build: 4600" at the end.
		for _, before := range []string{"build: ", "b"} {
			if _, s, ok := bytes.Cut(s, []byte(before)); ok {
				if e.lavc, _ = number(s); e.lavc > 0 {
					break
				}
			}
		}
	}
}

func (e *encoder) isDivX() bool {
	return e.xvid == 0 && (e.divx > 0 || e.silent && e.lavc == 0)
}

// ownTrajectory is true for a DivX that writes how far the corners of a picture
// moved without one of the markers, and in the parts that the layer divides
// samples in, where the standard has halves. It rounds the average motion
// towards zero.
func (e *encoder) ownTrajectory() bool { return e.divx == 500 && e.divxBuild == 413 }

// fieldChroma says that vectors of fields are halved for chroma without
// keeping the odd bit of their vertical part.
func (e *encoder) fieldChroma() bool { return e.isDivX() }

// chroma returns half a vector that counts quarters of a sample. What lies
// between is rounded towards zero, but not by some early encoders.
func (e *encoder) chroma(v int) int {
	switch {
	case e.xvid == 1, e.xvid == 0 && e.divx >= 500 && e.divx < 503 && e.divxBuild < 1814:
		return v>>1 | v&1
	case e.xvid == 0 && e.divx >= 503 && e.divxBuild < 1814:
		return v>>1 + int(0x8c>>(v&7)&1)
	}
	return v / 2
}

// trueEdges says that the samples outside a reference picture are those at the
// edges of what is shown, not those at the edges of its macroblocks.
func (e *encoder) trueEdges() bool {
	return e.xvid > 0 && e.xvid <= 12 || e.isDivX() && e.divx < 500 || e.lavc > 0 && e.lavc < 4670
}

// halves says that fields with quarter samples are predicted in two halves, each
// 8 samples wide. It matters because what lies outside a block isn't read to find
// what is between its samples. The standard has one block of 16; FFmpeg's encoder
// does as its decoder does.
func (e *encoder) halves() bool { return e.lavc > 0 }
