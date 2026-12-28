package decode

import (
	"errors"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/av1"
)

// software is package av1 as a backend.
type software struct {
	d     av1.Decoder
	scale int64
}

func openAV1(t media.Track) (backend, error) { return &software{scale: t.Timescale}, nil }

func (s *software) info() Info { return Info{Name: "radgo AV1"} }

func (s *software) decode(p media.Packet) ([]*video.Frame, error) {
	fs, err := s.d.Decode(p.Data)
	if err != nil {
		if errors.Is(err, av1.ErrUnsupported) {
			return nil, fmt.Errorf("%w: %w", ErrLost, err)
		}
		return nil, fmt.Errorf("%w: %w", ErrData, err)
	}
	if p.Discard {
		return nil, nil
	}
	var out []*video.Frame
	for _, f := range fs {
		v, err := fromAV1(f)
		if err != nil {
			return out, err
		}
		v.Time, v.Duration, v.Key = timeOf(p.PTS, s.scale), timeOf(p.Duration, s.scale), p.Key
		out = append(out, v)
	}
	return out, nil
}

func (s *software) drain() ([]*video.Frame, error) { return nil, s.reset() }

func (s *software) reset() error {
	s.d = av1.Decoder{}
	return nil
}

func (s *software) close() {}

// timeOf returns ticks of a track as a time.
func timeOf(ticks, scale int64) time.Duration {
	if scale <= 0 {
		return 0
	}
	return media.ToDuration(ticks, scale)
}

// fromAV1 copies a frame of package av1.
func fromAV1(f *av1.Frame) (*video.Frame, error) {
	var format video.Format
	switch {
	case f.Monochrome:
		format = map[int]video.Format{8: video.Gray, 10: video.GrayP10, 12: video.GrayP12}[f.BitDepth]
	case f.SubsamplingX == 0:
		format = map[int]video.Format{8: video.I444, 10: video.I444P10, 12: video.I444P12}[f.BitDepth]
	case f.SubsamplingY == 0:
		format = map[int]video.Format{8: video.I422, 10: video.I422P10, 12: video.I422P12}[f.BitDepth]
	default:
		format = map[int]video.Format{8: video.I420, 10: video.I420P10, 12: video.I420P12}[f.BitDepth]
	}
	v, err := video.NewFrame(format, f.Width, f.Height)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrData, err)
	}
	v.RenderWidth, v.RenderHeight, v.Color = f.RenderWidth, f.RenderHeight, f.Color
	switch f.ChromaSamplePosition {
	case 1:
		v.Chroma = video.ChromaLeft
	case 2:
		v.Chroma = video.ChromaTopLeft
	}
	for i, p := range [][]uint16{f.Y, f.U, f.V}[:format.Planes()] {
		stride := f.CStride
		if i == 0 {
			stride = f.YStride
		}
		row, rows := format.PlaneSize(i, f.Width, f.Height)
		for y := range rows {
			dst, src := v.Planes[i][y*row:][:row], p[y*stride:]
			if format.SampleBytes() == 1 {
				for x := range dst {
					dst[x] = byte(src[x])
				}
				continue
			}
			for x := range row / 2 {
				dst[2*x], dst[2*x+1] = byte(src[x]), byte(src[x]>>8)
			}
		}
	}
	return v, nil
}
