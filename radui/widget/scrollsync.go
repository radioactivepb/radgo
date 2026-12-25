package widget

import (
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

// DefaultScrollSyncHold is how long ScrollSync leaves the editor alone
// after the preview's Markdown changes (ScrollSync.Hold).
const DefaultScrollSyncHold = time.Second

// ScrollSync keeps a Markdown editor and its preview scrolled to the
// same place, in both directions: scrolling the editor brings the
// preview's block for the source line at the editor's top into view,
// as far into the block as the editor is into its source, and
// scrolling the preview moves the editor to that block's source. Make
// one with NewScrollSync. It runs on the UI goroutine, from the two
// views' OnScroll callbacks.
//
// The preview may lag behind the editor (an app usually sets its
// Markdown after a pause in typing); its blocks are matched by source
// offset all the same, so the two line up again once it catches up.
// For Hold after SetMarkdown changes the preview's Markdown, the
// preview's own scrolling (its content grew or shrank) does not move
// the editor.
type ScrollSync struct {
	// Enabled, if set, is asked before each sync; false leaves both
	// views alone (the preview is hidden, the user turned sync off).
	Enabled func() bool
	// Hold is how long after the preview's Markdown changes its
	// scrolling does not move the editor. Zero means
	// DefaultScrollSyncHold.
	Hold time.Duration

	editor  *TextArea
	preview *MarkdownView
	scroll  *ScrollView
	syncing bool
	now     func() time.Time
}

// NewScrollSync syncs editor with preview, shown in scroll (directly or
// inside padding or other wrappers). It sets editor.OnScroll and
// scroll.OnScroll, calling any callback already set there first; an
// app that sets them afterwards calls EditorScrolled and
// PreviewScrolled from its own.
func NewScrollSync(editor *TextArea, preview *MarkdownView, scroll *ScrollView) *ScrollSync {
	s := &ScrollSync{editor: editor, preview: preview, scroll: scroll, now: time.Now}
	prevEd, prevSc := editor.OnScroll, scroll.OnScroll
	editor.OnScroll = func(p gfx.Point) {
		if prevEd != nil {
			prevEd(p)
		}
		s.EditorScrolled()
	}
	scroll.OnScroll = func(p gfx.Point) {
		if prevSc != nil {
			prevSc(p)
		}
		s.PreviewScrolled()
	}
	return s
}

func (s *ScrollSync) on() bool {
	return !s.syncing && (s.Enabled == nil || s.Enabled())
}

// previewTop is where the preview starts inside the scroll view's
// content (padding above it).
func (s *ScrollSync) previewTop() float64 {
	return s.preview.WindowRect().Y - s.scroll.WindowRect().Y + s.scroll.Offset().Y
}

// held reports whether the hold after the preview's last Markdown
// change (MarkdownView.SetMarkdown) is running.
func (s *ScrollSync) held() bool {
	changed := s.preview.changedAt
	hold := s.Hold
	if hold == 0 {
		hold = DefaultScrollSyncHold
	}
	return !changed.IsZero() && s.now().Sub(changed) < hold
}

// EditorScrolled scrolls the preview to match the editor.
func (s *ScrollSync) EditorScrolled() {
	if !s.on() {
		return
	}
	s.syncing = true
	defer func() { s.syncing = false }()
	ed := s.editor
	if ed.Offset().Y == 0 {
		s.scroll.ScrollTo(gfx.Point{})
		return
	}
	// The source at the top of the editor; blank lines between blocks
	// belong to no block, so take the next one.
	src := ed.Text()
	// Where the top line starts: the lesser of its two ends, as a
	// right-to-left line starts at the right.
	i := min(ed.TextAt(gfx.Point{X: ed.pad() + 1}), ed.TextAt(gfx.Point{X: ed.Bounds().W - ed.pad() - 1}))
	for i < len(src) && (src[i] == '\n' || src[i] == '\r' || src[i] == ' ' || src[i] == '\t') {
		i++
	}
	b, r, ok := s.preview.SourceBlock(i)
	if !ok {
		return
	}
	ys, ye := ed.TextRect(b.Source).Y, ed.TextRect(b.SourceEnd).Y
	f := 0.0
	if ye > ys {
		f = max(0, min(-ys/(ye-ys), 1))
	}
	s.scroll.ScrollTo(gfx.Point{Y: s.previewTop() + r.Y + f*r.H})
}

// PreviewScrolled scrolls the editor to match the preview.
func (s *ScrollSync) PreviewScrolled() {
	if !s.on() {
		return
	}
	s.syncing = true
	defer func() { s.syncing = false }()
	if s.held() {
		// The preview moved because its content changed (its scroll
		// range shrank while typing): the editor stays where it is.
		return
	}
	ed := s.editor
	if s.scroll.Offset().Y == 0 {
		ed.ScrollTo(gfx.Point{})
		return
	}
	top := s.scroll.Offset().Y - s.previewTop()
	x := s.preview.Bounds().W / 2
	for dy := 0.0; dy < 64; dy += 8 { // step over the gaps between blocks
		b, r, ok := s.preview.BlockAt(gfx.Point{X: x, Y: top + dy})
		if !ok {
			continue
		}
		f := max(0, min((top-r.Y)/max(r.H, 1), 1))
		off := ed.Offset().Y
		ys, ye := ed.TextRect(b.Source).Y+off, ed.TextRect(b.SourceEnd).Y+off
		ed.ScrollTo(gfx.Point{Y: ys + f*(ye-ys)})
		return
	}
}
