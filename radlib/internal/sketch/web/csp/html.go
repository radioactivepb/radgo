package csp

import (
	"git.radon.win/radon/radlib-go/v2/web/html"
)

// HTMLElement adapts a parsed web/html element to [Element], for tests and
// for documents handled without web/dom. The nonce slot is the nonce
// attribute's value (no nonce hiding has happened in a parse tree), and
// Parser returns p. DuplicateAttribute is always false because web/html
// does not record that parse error yet (DESIGN.md, "Proposed changes to
// existing packages"). n must be an element node; n is retained and must
// not be modified while the Element is in use.
func HTMLElement(n *html.Node, p ParserMetadata) Element { panic("unimplemented") }
