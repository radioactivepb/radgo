// Package pagehook gives doc/odf what doc/docx keeps in unexported fields
// about a document that a reader saw, so that docx needs no exported names for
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
)
