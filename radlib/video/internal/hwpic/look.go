package hwpic

import (
	"image"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/av1hdr"
	"git.radon.win/radon/radgo/radlib/video/internal/h264"
	"git.radon.win/radon/radgo/radlib/video/internal/h265"
	"git.radon.win/radon/radgo/radlib/video/internal/vp9"
)

// Look is what a frame looks like once it is decoded.
type Look struct {
	Crop   image.Rectangle // of the coded picture
	Render image.Point     // zero: the size of Crop
	Gray   bool
	Color  media.ColorInfo
	Chroma video.ChromaSite
}

// Looks keeps the looks of a stream's sequence parameter sets, of which there are
// one or two at a time.
type Looks[SPS comparable] map[SPS]*Look

// Of returns the look of s, which make makes the first time.
func (l *Looks[SPS]) Of(s SPS, make func() *Look) *Look {
	if x := (*l)[s]; x != nil {
		return x
	}
	if len(*l) > 32 || *l == nil {
		*l = Looks[SPS]{}
	}
	x := make()
	(*l)[s] = x
	return x
}

// H264 returns the look of a sequence's pictures. color is the track's, for
// streams that don't say.
func H264(s *h264.SPS, color media.ColorInfo) *Look {
	x, y, w, h := s.Crop()
	sw, sh := s.SampleAspect()
	l := &Look{
		Crop: image.Rect(x, y, x+w, y+h), Render: aspect(w, h, sw, sh), Gray: s.ChromaFormatIdc == 0, Color: color,
	}
	if v := s.VUI; v != nil {
		if v.VideoSignalTypePresent {
			l.Color.FullRange = v.VideoFullRange
		}
		if v.ColourDescriptionPresent {
			l.Color.Primaries, l.Color.Transfer, l.Color.Matrix = int(v.ColourPrimaries), int(v.TransferCharacteristics), int(v.MatrixCoefficients)
		}
		l.Chroma = chromaSite(v.ChromaLocInfoPresent, v.ChromaSampleLocTypeTop)
	}
	return l
}

// H265 is [H264] for H.265.
func H265(s *h265.SPS, color media.ColorInfo) *Look {
	x, y, w, h := s.Crop()
	l := &Look{Crop: image.Rect(x, y, x+w, y+h), Gray: s.ChromaFormatIDC == 0, Color: color}
	if v := s.VUI; v != nil {
		if v.AspectRatioInfoPresentFlag {
			sw, sh := h264.SampleAspect(v.AspectRatioIDC, v.SARWidth, v.SARHeight)
			l.Render = aspect(w, h, sw, sh)
		}
		if v.VideoSignalTypePresentFlag {
			l.Color.FullRange = v.VideoFullRangeFlag
		}
		if v.ColourDescriptionPresentFlag {
			l.Color.Primaries, l.Color.Transfer, l.Color.Matrix = int(v.ColourPrimaries), int(v.TransferCharacteristics), int(v.MatrixCoeffs)
		}
		l.Chroma = chromaSite(v.ChromaLocInfoPresentFlag, v.ChromaSampleLocTypeTopField)
	}
	return l
}

// VP9 returns the look of a picture. color is the track's.
func VP9(p *vp9.Picture, color media.ColorInfo) *Look {
	l := &Look{Crop: image.Rect(0, 0, p.Width, p.Height), Color: color}
	if p.RenderWidth != p.Width || p.RenderHeight != p.Height {
		l.Render = image.Pt(p.RenderWidth, p.RenderHeight)
	}
	k := &p.Header.Color
	l.Color.FullRange = k.ColorRange
	// The file knows more than the stream, if it says something.
	if l.Color.Matrix == 0 || l.Color.Matrix == 2 {
		if m := [8]int{0, 6, 1, 6, 7, 9, 0, 0}[k.ColorSpace&7]; m != 0 {
			l.Color.Matrix = m
		}
	}
	return l
}

// AV1 is [VP9] for AV1.
func AV1(p *av1hdr.Picture, color media.ColorInfo) *Look {
	k := &p.Sequence.Color
	l := &Look{Crop: image.Rect(0, 0, p.Width, p.Height), Gray: k.Monochrome, Color: color}
	if p.RenderWidth != p.Width || p.RenderHeight != p.Height {
		l.Render = image.Pt(p.RenderWidth, p.RenderHeight)
	}
	l.Color.FullRange = k.ColorRange
	if k.ColorDescriptionPresent {
		l.Color.Primaries, l.Color.Transfer, l.Color.Matrix = int(k.ColorPrimaries), int(k.TransferCharacteristics), int(k.MatrixCoefficients)
	}
	l.Chroma = [4]video.ChromaSite{video.ChromaUnknown, video.ChromaLeft, video.ChromaTopLeft, video.ChromaUnknown}[k.ChromaSamplePosition&3]
	return l
}

// aspect returns the size to show a picture at whose pixels have the shape
// sw:sh, or zero for square ones.
func aspect(w, h, sw, sh int) image.Point {
	if sw <= 0 || sh <= 0 || sw == sh {
		return image.Point{}
	}
	if sw > sh {
		return image.Pt(int(min((int64(w)*int64(sw)+int64(sh)/2)/int64(sh), 1<<16)), h)
	}
	return image.Pt(w, int(min((int64(h)*int64(sh)+int64(sw)/2)/int64(sw), 1<<16)))
}

// chromaSite turns the number of H.273 for the place of chroma samples into
// the package's.
func chromaSite(present bool, n uint8) video.ChromaSite {
	if !present || n > 2 {
		return video.ChromaUnknown
	}
	return [...]video.ChromaSite{video.ChromaLeft, video.ChromaCenter, video.ChromaTopLeft}[n]
}
