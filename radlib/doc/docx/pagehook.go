package docx

import "git.radon.win/radon/radgo/radlib/doc/internal/pagehook"

func init() {
	pagehook.MarkRead = func(d any) { d.(*Document).markRead() }
	pagehook.Wins = func(d any) (size, margins bool) {
		doc := d.(*Document)
		return doc.overrides(doc.Section)
	}
	pagehook.Zeros = func(p any) (margins, header, footer bool) {
		s := p.(*PageSetup)
		return s.zeroMargins, s.zeroHeader, s.zeroFooter
	}
	pagehook.SetZeros = func(p any, margins, header, footer bool) {
		s := p.(*PageSetup)
		s.zeroMargins, s.zeroHeader, s.zeroFooter = margins, header, footer
	}
}

// markRead records PageSize and Margins as a reader set them.
func (d *Document) markRead() { d.readSize, d.readMargins = d.PageSize, d.Margins }

// overrides reports whether PageSize and Margins win over the page of s:
// when set, different from it, and not what a reader put there.
func (d *Document) overrides(s *Section) (size, margins bool) {
	size = d.PageSize.Width > 0 && d.PageSize.Height > 0 && d.PageSize != s.Page.Size && d.PageSize != d.readSize
	margins = d.Margins > 0 && d.Margins != s.Page.Margins.Left && d.Margins != d.readMargins
	return size, margins
}
