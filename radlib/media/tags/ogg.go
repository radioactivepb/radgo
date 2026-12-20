package tags

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radlib-go/v2/media"
	"git.radon.win/radon/radlib-go/v2/media/ogg"
)

// readOgg reads the comment header of the first Opus, Vorbis or FLAC
// stream and its duration.
func (s *state) readOgg() error {
	s.format = FormatOgg
	pr := ogg.NewPageReader(io.NewSectionReader(s.r, 0, s.size))
	var (
		serial  uint32
		codec   string
		found   bool
		packets [][]byte
		partial []byte
		inPart  bool
		need    = 2 // header packets to collect
		ol      *oggLayout
	)
	if s.lay != nil {
		ol = &oggLayout{}
		s.lay.ogg = ol
	}
	for len(packets) < need {
		pg, err := pr.ReadPage()
		if err == io.EOF || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrFormat, err)
		}
		if pr.Skipped > 1<<20 {
			break // a megabyte of garbage: give up on the headers
		}
		if err := s.spend(int64(len(pg.Data))); err != nil {
			return err
		}
		if !found {
			if pg.Flags&ogg.FlagBOS == 0 {
				break // past the BOS pages: no audio stream we know
			}
			parts, _ := pg.Packets()
			if len(parts) == 0 {
				continue
			}
			switch first := parts[0]; {
			case bytes.HasPrefix(first, []byte("OpusHead")):
				codec = media.CodecOpus
			case bytes.HasPrefix(first, []byte("\x01vorbis")):
				codec = media.CodecVorbis
				if ol != nil {
					need = 3 // the setup header too, to write it back
				}
			case bytes.HasPrefix(first, []byte("\x7fFLAC")) && len(first) >= 9:
				codec = media.CodecFLAC
				need = 1 + int(binary.BigEndian.Uint16(first[7:]))
				if need == 1 {
					need = 1 << 20 // unknown: up to the last-block flag
				}
			default:
				continue
			}
			found, serial = true, pg.Serial
		}
		if pg.Serial != serial {
			continue
		}
		if ol != nil {
			if len(ol.pages) >= maxOggHeaderPages {
				return fmt.Errorf("%w: more than %d Ogg header pages", ErrTooLarge, maxOggHeaderPages)
			}
			ol.pages = append(ol.pages, oggPageRef{pos: pg.Pos, n: int64(27 + len(pg.Segments) + len(pg.Data)),
				seq: pg.Sequence, flags: pg.Flags})
		}
		parts, lastComplete := pg.Packets()
		for i, b := range parts {
			if i == 0 && pg.Flags&ogg.FlagContinued != 0 {
				if !inPart {
					continue
				}
				partial = append(partial, b...)
			} else {
				partial = append(partial[:0:0], b...)
				if ol != nil {
					if inPart { // the unfinished packet before is dropped
						ol.starts = ol.starts[:len(ol.starts)-1]
					}
					ol.starts = append(ol.starts, oggAt{page: len(ol.pages) - 1, edge: i == 0})
				}
			}
			inPart = true
			if i == len(parts)-1 && !lastComplete {
				break
			}
			packets = append(packets, partial)
			partial, inPart = nil, false
			if ol != nil {
				ol.ends = append(ol.ends, oggAt{page: len(ol.pages) - 1, edge: i == len(parts)-1})
			}
			if codec == media.CodecFLAC && len(packets) > 1 {
				if b := packets[len(packets)-1]; len(b) == 0 || b[0]&0x80 != 0 {
					need = len(packets)
				}
			}
			if len(packets) >= need {
				break
			}
		}
	}
	if !found {
		return fmt.Errorf("%w: no Opus, Vorbis or FLAC stream in Ogg file", ErrUnknownFormat)
	}
	p := &part{source: SourceVorbis}
	s.parts = append(s.parts, p)
	if ol != nil {
		ol.codec, ol.serial, ol.packets, ol.need = codec, serial, packets, need
	}
	if len(packets) == 0 {
		return nil
	}
	var rate, preskip int64
	head := packets[0]
	switch codec {
	case media.CodecOpus:
		rate = 48000
		if len(head) >= 12 {
			preskip = int64(binary.LittleEndian.Uint16(head[10:]))
		}
		if len(packets) > 1 && bytes.HasPrefix(packets[1], []byte("OpusTags")) {
			// Data after the comments is binary (RFC 7845 section
			// 5.2), not more comments.
			b := packets[1][8:]
			if end := vorbisCommentsEnd(b); end >= 0 {
				b = b[:end]
			}
			if err := s.vorbisComments(p, b); err != nil {
				return err
			}
		}
	case media.CodecVorbis:
		if len(head) >= 16 {
			rate = int64(binary.LittleEndian.Uint32(head[12:]))
		}
		if len(packets) > 1 && bytes.HasPrefix(packets[1], []byte("\x03vorbis")) {
			if err := s.vorbisComments(p, packets[1][7:]); err != nil {
				return err
			}
		}
	case media.CodecFLAC:
		if len(head) >= 17+18 {
			rate, _ = streamInfo(head[17:])
		}
		for _, b := range packets[1:] {
			if len(b) < 4 {
				continue
			}
			switch b[0] & 0x7F {
			case 4:
				if err := s.vorbisComments(p, b[4:]); err != nil {
					return err
				}
			case 6:
				if err := s.flacPicture(p, b[4:]); err != nil {
					return err
				}
			}
		}
	}
	if rate > 0 {
		if g := s.lastGranule(serial); g > preskip {
			s.duration = media.ToDuration(g-preskip, rate)
		}
	}
	return nil
}

// lastGranule finds the last granule position of the stream within the
// final 4 MiB of the file, or -1.
func (s *state) lastGranule(serial uint32) int64 {
	for _, w := range []int64{64 << 10, 1 << 20, 4 << 20} {
		start := max(0, s.size-w)
		pr := ogg.NewPageReader(io.NewSectionReader(s.r, start, s.size-start))
		last := int64(-1)
		for {
			pg, err := pr.ReadPage()
			if err != nil {
				break
			}
			if pg.Serial == serial && pg.Granule >= 0 {
				last = pg.Granule
			}
		}
		if last >= 0 || start == 0 {
			return last
		}
	}
	return -1
}
