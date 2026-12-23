package mailmsg_test

import (
	"fmt"
	"log"
	"net/mail"
	"os"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/net/mailmsg"
)

// Write a plain text message. With Date and MessageID set and no
// attachments, the output is the same on every run.
func ExampleMessage_WriteTo() {
	m := &mailmsg.Message{
		From:      &mail.Address{Name: "Zoë Tester", Address: "zoe@example.com"},
		To:        []*mail.Address{{Name: "Support", Address: "support@example.org"}},
		Bcc:       []*mail.Address{{Address: "archive@example.com"}}, // envelope only
		Subject:   "Grüße from the feedback form",
		Date:      time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC),
		MessageID: "feedback-1@example.com",
		Text:      "The export button does nothing.\n",
	}
	var b strings.Builder
	if _, err := m.WriteTo(&b); err != nil {
		log.Fatal(err)
	}
	fmt.Print(strings.ReplaceAll(b.String(), "\r\n", "\n"))
	// Output:
	// Date: Sun, 20 Dec 2026 09:30:00 +0000
	// From: =?utf-8?q?Zo=C3=AB_Tester?= <zoe@example.com>
	// To: "Support" <support@example.org>
	// Message-ID: <feedback-1@example.com>
	// Subject: =?utf-8?q?Gr=C3=BC=C3=9Fe_from_the_feedback_form?=
	// MIME-Version: 1.0
	// Content-Type: text/plain; charset=utf-8
	// Content-Transfer-Encoding: 7bit
	//
	// The export button does nothing.
}

// Build an HTML message with a text alternative, an inline image and an
// attachment, and save it as an .eml file that mail programs open.
func ExampleMessage_inlineImage() {
	logo := []byte("\x89PNG...") // the image's bytes
	cid, err := mailmsg.GenerateID("example.com")
	if err != nil {
		log.Fatal(err)
	}
	m := &mailmsg.Message{
		From:    &mail.Address{Address: "news@example.com"},
		To:      []*mail.Address{{Address: "reader@example.org"}},
		Subject: "Release notes",
		Text:    "Version 0.3 is out.",
		HTML:    `<p><img src="cid:` + cid + `" alt=""> Version <b>0.3</b> is out.</p>`,
		Inline:  []*mailmsg.Part{{ContentID: cid, ContentType: "image/png", Data: logo}},
		Attachments: []*mailmsg.Part{
			{Filename: "Résumé 2026.txt", Data: []byte("café ✓\n")},
		},
	}
	f, err := os.CreateTemp("", "*.eml")
	if err != nil {
		log.Fatal(err)
	}
	defer os.Remove(f.Name())
	if _, err := m.WriteTo(f); err != nil {
		log.Fatal(err)
	}
	if err := f.Close(); err != nil {
		log.Fatal(err)
	}
}

// Envelope gives the addresses an SMTP client sends to: Bcc included,
// domains in ASCII.
func ExampleMessage_Envelope() {
	m := &mailmsg.Message{
		From: &mail.Address{Address: "me@example.com"},
		To:   []*mail.Address{{Address: "a@bücher.example"}},
		Bcc:  []*mail.Address{{Address: "b@example.com"}},
	}
	from, to, err := m.Envelope()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(from, to)
	// Output: me@example.com [a@xn--bcher-kva.example b@example.com]
}
