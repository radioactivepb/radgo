// Package pagehook gives doc/odf what doc/docx keeps in unexported fields
// about a page that a reader saw, so that docx needs no exported names for
// it. docx sets the functions when it is initialised: importing docx is
// enough.
package pagehook

var (
	// MarkRead records the PageSize and Margins of a *docx.Document as a
	// reader set them: unchanged, they do not win over Section's page.
	MarkRead func(document any)
	// Wins reports whether the PageSize and the Margins of a
	// *docx.Document, whose Section is not nil, win over its page.
	Wins func(document any) (size, margins bool)
	// Zeros reports which of the margins, header distance and footer
	// distance of a *docx.PageSetup the file read had as 0, so that 0 is
	// not the default there.
	Zeros func(setup any) (margins, header, footer bool)
	// SetZeros records the same for a *docx.PageSetup a reader filled.
	SetZeros func(setup any, margins, header, footer bool)
)
