package matroska

import (
	"fmt"
	"io/fs"
	"strings"

	"git.radon.win/radon/radgo/radlib/media"
)

const (
	idAttachedFile    = 0x61A7
	idFileDescription = 0x467E
	idFileName        = 0x466E
	idFileMediaType   = 0x4660
	idFileData        = 0x465C
)

const (
	// DefaultMaxAttachments is the most attachments that are listed. Those
	// of a file with more are left out.
	//
	// Experimental: new in 1.5.
	DefaultMaxAttachments = 1024
	// DefaultMaxAttachment is the largest attachment, in bytes, that
	// ReadAttachment reads.
	//
	// Experimental: new in 1.5.
	DefaultMaxAttachment = 256 << 20

	maxAttachedText = 4096 // of a name or description
)

type attachment struct {
	info media.Attachment
	pos  int64 // of the element with the data
}

// Attachments lists the files inside the file, such as the fonts of its
// subtitles. It needs an input that can seek, and returns nil for others. What
// is read is their names; ReadAttachment reads the data. A damaged list gives
// what could be read.
//
// Experimental: new in 1.5.
func (rd *Reader) Attachments() []media.Attachment {
	if !rd.attachedRead && rd.attachedPos >= 0 && rd.er.Seekable() {
		rd.attachedRead = true
		rd.loadAttachments()
	}
	if len(rd.attached) == 0 {
		return nil
	}
	list := make([]media.Attachment, len(rd.attached))
	for i, a := range rd.attached {
		list[i] = a.info
	}
	return list
}

// loadAttachments reads the element at attachedPos without the files' data,
// and goes back to where the reader was.
func (rd *Reader) loadAttachments() {
	er := rd.er
	save := er.Pos()
	defer er.SeekTo(save)
	if er.SeekTo(rd.attachedPos) != nil {
		return
	}
	e, err := er.Next()
	if err != nil || e.ID != idAttachments || e.Size < 0 {
		return
	}
	// A file can be made of millions of elements that are none of these.
	const maxElements = 16 * DefaultMaxAttachments
	n := 0
	next := func(end int64) (Element, bool) {
		if n++; n > maxElements || er.Pos() >= end {
			return Element{}, false
		}
		e, err := er.Next()
		return e, err == nil && e.Size >= 0 && e.Size <= end-er.Pos()
	}
	end := er.Pos() + e.Size
	for len(rd.attached) < DefaultMaxAttachments {
		e, ok := next(end)
		if !ok {
			return
		}
		fileEnd := er.Pos() + e.Size
		if e.ID == idAttachedFile {
			a := attachment{pos: -1}
			for {
				e, ok := next(fileEnd)
				if !ok {
					break
				}
				var text *string
				switch e.ID {
				case idFileName:
					text = &a.info.Name
				case idFileMediaType:
					text = &a.info.MediaType
				case idFileDescription:
					text = &a.info.Description
				case idFileData:
					a.pos, a.info.Size = e.Offset, e.Size
				}
				if text != nil && e.Size <= maxAttachedText {
					p, err := er.Payload(e, maxAttachedText)
					if err != nil {
						return
					}
					*text = strings.TrimRight(strings.ToValidUTF8(string(p), "\uFFFD"), "\x00")
				} else if er.Skip(e.Size) != nil {
					return
				}
			}
			if a.pos >= 0 {
				rd.attached = append(rd.attached, a)
			}
		}
		if n > maxElements || er.SeekTo(fileEnd) != nil {
			return
		}
	}
}

// ReadAttachment reads a file that Attachments lists, by its place there. The
// next packet stays the same. For a file larger than DefaultMaxAttachment the
// error is ErrTooLarge.
//
// Experimental: new in 1.5.
func (rd *Reader) ReadAttachment(i int) ([]byte, error) {
	rd.Attachments()
	if i < 0 || i >= len(rd.attached) {
		return nil, fmt.Errorf("matroska: attachment %d: %w", i, fs.ErrNotExist)
	}
	er := rd.er
	save := er.Pos()
	data, err := func() ([]byte, error) {
		if err := er.SeekTo(rd.attached[i].pos); err != nil {
			return nil, err
		}
		e, err := er.Next()
		if err != nil {
			return nil, unexpected(err)
		}
		return er.Payload(e, DefaultMaxAttachment)
	}()
	if back := er.SeekTo(save); err == nil {
		err = back
	}
	if err != nil {
		return nil, pkgError(wrapf(err, "attachment %d", i))
	}
	return data, nil
}
