// Package sanitize reduces untrusted HTML to an allow-list of elements,
// attributes and URL schemes, for apps that store, export, forward or
// show HTML they did not write: feed content and podcast show notes,
// chat messages with HTML bodies, mail previews, pasted rich text and
// Markdown with raw HTML.
//
//	clean, err := sanitize.UGC().Sanitize(untrusted)
//	if err != nil {
//		return err // sanitize.ErrTooLarge
//	}
//
// It is built on web/html, which parses the way browsers do, so the
// sanitizer sees the same tree a browser would build from the same
// bytes, including the parser's error recovery, entity decoding and
// foreign content rules.
//
// # Policies
//
// A Policy lists the allowed elements, the attributes allowed on each
// and everywhere, the URL schemes allowed in URL attributes, and which
// CSS properties a style attribute may keep. Three presets return a
// fresh Policy to use as is or adjust:
//
//   - Basic: inline formatting, paragraphs, lists, blockquote, pre and
//     links, for chat messages and comments.
//   - UGC: Basic plus headings, images, tables and a few style
//     properties, for feed content, show notes and mail.
//   - StrictText: no markup at all, only escaped text.
//
// Elements that are not allowed are unwrapped: their contents stay,
// separated by a space where the element was a block. Links get the rel
// keywords in Policy.LinkRel ("noopener noreferrer nofollow" in the
// presets), and relative URLs are made absolute against Policy.BaseURL
// when it is set.
//
// # Always removed
//
// Whatever the Policy says, these never pass:
//
//   - SVG and MathML elements, with their contents (namespace confusion
//     between HTML and foreign content is a main source of bypasses);
//   - script, style, template, noscript, iframe, frame, frameset, object,
//     embed, applet, param, portal, fencedframe, xmp, plaintext,
//     noembed, noframes, title, textarea, select, selectedcontent,
//     datalist, head, meta, link, base, basefont and bgsound, with their
//     contents;
//   - comments, doctypes and processing instructions;
//   - event handler attributes (any attribute starting with "on"), srcdoc,
//     ping and is;
//   - URL attributes whose scheme is not in Policy.URLSchemes, data: URLs
//     other than raster images in img src and srcset (only with
//     Policy.AllowDataImages), URLs with a colon that does not end a
//     valid scheme, and http, https, ws, wss, ftp and file URLs without
//     "//" after the colon ("https:/x"), which browsers read as relative
//     (unless BaseURL has that scheme and resolves them). Scheme checks
//     see the URL as browsers do: after entity decoding, with leading and
//     trailing controls and spaces and every tab and newline removed;
//   - style values with url(), image-set(), expression(), escapes, strings
//     or any function other than the color and math functions.
//
// Allowing id or name lets content shadow globals of the page it is
// shown in (DOM clobbering); the presets allow neither.
//
// # Mutation XSS
//
// Serialized HTML does not always parse back to the tree it came from:
// a div inside a p, table content outside a cell, or text that looks
// like markup inside raw-text elements. Sanitize therefore re-parses its
// own output and sanitizes it again until nothing changes, so the returned string parses, as the
// contents of a body element, to exactly the tree that was checked.
// Output placed in other contexts (inside a table, a raw-text element or
// an attribute) is not covered.
//
// # Plain text
//
// PlainText turns a tree into readable text, keeping paragraph, line
// and list breaks, for notifications, previews and search indexes.
//
// # Budgets
//
// Policy.MaxBytes (DefaultMaxBytes, 4 MiB) bounds the input and output,
// MaxNodes (DefaultMaxNodes) the nodes read, MaxDepth (DefaultMaxDepth,
// 128) the nesting kept, and MaxStyleBytes a style attribute. Over the
// first two, calls return ErrTooLarge. MaxNodes is checked while
// sanitizing, after the input has been parsed, so it does not bound the
// parse itself: parsing costs about a second per MiB of hostile input.
// On request paths set a smaller MaxBytes (64 KiB for a comment, say)
// so that too large an input is refused before it is parsed.
//
// # Status
//
// Experimental: tested against a hostile-input corpus (OWASP filter
// evasion cases, DOMPurify-style mutation XSS and namespace confusion
// vectors) and fuzzed for a fixed-point, allow-list-only output, but
// not yet checked against a reference sanitizer's full test suite. The
// API may change in any release.
package sanitize
