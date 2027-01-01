package matroska

import (
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/chapters"
)

const (
	idEditionEntry       = 0x45B9
	idEditionFlagHidden  = 0x45BD
	idEditionFlagDefault = 0x45DB
	idChapterAtom        = 0xB6
	idChapterTimeStart   = 0x91
	idChapterTimeEnd     = 0x92
	idChapterFlagHidden  = 0x98
	idChapterFlagEnabled = 0x4598
	idChapterDisplay     = 0x80
	idChapString         = 0x85
	idChapLanguage       = 0x437C
	idChapLanguageIETF   = 0x437D
)

// maxChapterDepth bounds how deep chapters can lie in one another.
const maxChapterDepth = 8

// parseChapters reads a Chapters element: the chapters of the default
// edition, or else of the first one that is not hidden. A damaged element
// gives what could be read.
func (rd *Reader) parseChapters(p []byte) {
	rd.chaptersRead = true
	var best []media.Chapter
	found, isDefault := false, false
	children(p, func(id uint32, d []byte) error {
		if id != idEditionEntry || isDefault {
			return nil
		}
		hidden, def := false, false
		children(d, func(id uint32, d []byte) error {
			switch id {
			case idEditionFlagHidden:
				hidden = readUint(d) != 0
			case idEditionFlagDefault:
				def = readUint(d) != 0
			}
			return nil
		})
		if hidden || found && !def {
			return nil
		}
		var list []media.Chapter
		parseAtoms(d, 0, &list)
		best, found, isDefault = list, true, def
		return nil
	})
	rd.chapterList = best
}

// parseAtoms appends the chapters among the children of p, and those in
// them.
func parseAtoms(p []byte, depth int, list *[]media.Chapter) {
	children(p, func(id uint32, d []byte) error {
		if id != idChapterAtom || len(*list) >= chapters.Max {
			return nil
		}
		c := media.Chapter{}
		hidden, enabled, shown := false, true, false
		children(d, func(id uint32, d []byte) error {
			switch id {
			case idChapterTimeStart:
				c.Start = time.Duration(min(readUint(d), 1<<62))
			case idChapterTimeEnd:
				c.End = time.Duration(min(readUint(d), 1<<62))
			case idChapterFlagHidden:
				hidden = readUint(d) != 0
			case idChapterFlagEnabled:
				enabled = readUint(d) != 0
			case idChapterDisplay:
				if shown {
					return nil // the first title is the file's own
				}
				shown = true
				c.Language = "eng"
				ietf := ""
				children(d, func(id uint32, d []byte) error {
					switch id {
					case idChapString:
						c.Title = chapters.Title(d)
					case idChapLanguage:
						c.Language = strings.TrimRight(string(d[:min(len(d), 64)]), "\x00")
					case idChapLanguageIETF:
						ietf = strings.TrimRight(string(d[:min(len(d), 64)]), "\x00")
					}
					return nil
				})
				if ietf != "" {
					c.Language = ietf
				}
			}
			return nil
		})
		if !enabled {
			return nil
		}
		if !hidden {
			*list = append(*list, c)
		}
		if depth < maxChapterDepth {
			parseAtoms(d, depth+1, list)
		}
		return nil
	})
}

// Chapters returns the file's chapters, ordered by their start. When they
// are at the end of the file, only a seekable input has them before
// ReadPacket gets there.
//
// Experimental: new in 1.3.
func (rd *Reader) Chapters() []media.Chapter {
	if !rd.chaptersRead && rd.chaptersPos >= 0 && rd.er.Seekable() {
		rd.loadChapters()
	}
	return chapters.Finish(rd.chapterList, rd.Duration)
}

// loadChapters reads the Chapters element at chaptersPos, which the SeekHead
// names, and goes back to where the reader was.
func (rd *Reader) loadChapters() {
	er := rd.er
	save := er.Pos()
	defer er.SeekTo(save)
	rd.chaptersRead = true
	if er.SeekTo(rd.chaptersPos) != nil {
		return
	}
	e, err := er.Next()
	if err != nil || e.ID != idChapters {
		return
	}
	p, err := er.Payload(e, rd.maxHeader)
	if err != nil {
		return
	}
	rd.parseChapters(p)
}
