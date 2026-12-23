// Package mailmsg builds Internet mail messages (RFC 5322) with MIME
// bodies (RFC 2045 to 2049): a text body, an HTML body or both, inline
// images and attachments. Non-ASCII display names and subjects are
// written as RFC 2047 encoded words, non-ASCII file names with RFC 2231,
// and non-ASCII domains in their IDNA (punycode) form.
//
// Fill in a [Message] and call [Message.WriteTo]. The result can be saved
// as an .eml file, sent through a provider's HTTP API that takes a raw
// MIME message (the Gmail API and Microsoft Graph both do), or submitted
// over SMTP with net/mailsubmit, which uses [Message.Envelope] for the
// SMTP envelope.
//
//	m := &mailmsg.Message{
//		From:    &mail.Address{Name: "Zoë", Address: "zoe@example.com"},
//		To:      []*mail.Address{{Address: "support@example.org"}},
//		Subject: "Feedback",
//		Text:    "The export button does nothing.",
//	}
//	report, err := mailmsg.AttachFile("crash.txt")
//	if err != nil {
//		return err
//	}
//	m.Attachments = append(m.Attachments, report)
//	_, err = m.WriteTo(f)
//
// The structure is multipart/mixed (the body, then the attachments)
// around multipart/alternative (the text, then the HTML) around
// multipart/related (the HTML and its inline parts); a level with one
// child is left out. Text and HTML are written as 7bit when they are
// ASCII with lines of at most 998 characters, else as quoted-printable
// with charset=utf-8, and line ends become CRLF. Parts are written in
// base64. So the message needs no 8BITMIME. Header lines are folded at
// 78 characters, or 76 when they hold encoded words (RFC 2047), where
// the content allows.
//
// An attachment's non-ASCII name goes in the Content-Disposition
// filename parameter as RFC 2231 (split into numbered sections when
// long), and also in the Content-Type name parameter as RFC 2047 encoded
// words, which RFC 2047 does not allow there but which Outlook reads and
// Gmail and Thunderbird write.
//
// This package writes messages; it does not read them. To read one, use
// net/mail.ReadMessage and mime/multipart.Reader.
//
// Not supported: message/* and multipart/* parts (a forwarded message
// as an attachment), group syntax in address lists, comments, S/MIME
// and OpenPGP, and DKIM signing.
//
// # Security
//
// The header is built from the Message's fields, so the package refuses
// anything that could change the header's structure: CR, LF and other
// control characters in names, subjects and header values, invalid
// UTF-8, addresses that net/mail does not parse back to the same address,
// and extra fields that would replace one the Message sets. It also
// refuses bidi override, embedding and isolate characters in names,
// subjects, header values and file names, and controls, format
// characters and spaces in local parts, which can make text or an
// address show as another; and text that looks like an RFC 2047 word is
// encoded, so a reader does not decode it into something else. Bcc
// addresses are never written to the header. Multipart boundaries are
// random for each write. No X-Mailer or User-Agent field is added, and
// the Message-ID is random, so a message does not reveal the program or
// machine that made it.
//
// A non-ASCII local part ("josé@example.com") cannot be encoded and is
// written in UTF-8 (RFC 6532); [Message.NeedsSMTPUTF8] reports it, and
// only a server with SMTPUTF8 accepts such a message.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Checked by reading the output back
// with net/mail, mime/multipart and mime.WordDecoder, and with Python's
// email package (see radlib/internal/interop), which decodes every value
// and reports no defect other than the RFC 2047 name parameter and RFC
// 6532 addresses. How mail programs show the result (the RFC 2047 name
// parameter, inline images in Outlook) is not yet checked.
package mailmsg
