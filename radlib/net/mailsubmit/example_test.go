package mailsubmit_test

import (
	"context"
	"errors"
	"log"
	"net/mail"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/sasl"
	"git.radon.win/radon/radgo/radlib/net/mailmsg"
	"git.radon.win/radon/radgo/radlib/net/mailsubmit"
)

// Send a raw message through a provider on port 587 with STARTTLS and a
// password (for Gmail, an app password).
func Example() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := mailsubmit.Dial(ctx, "smtp.example.com", &mailsubmit.Options{
		Credentials: &sasl.Credentials{Username: "me@example.com", Password: "app password"},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	msg := "From: me@example.com\r\nTo: you@example.org\r\nSubject: hi\r\n\r\nHello.\r\n"
	err = c.Send(ctx, "me@example.com", []string{"you@example.org"}, strings.NewReader(msg), nil)
	var rcpt *mailsubmit.RecipientError
	switch {
	case errors.As(err, &rcpt):
		log.Printf("refused, nothing sent: %v", rcpt.Recipients)
	case err != nil:
		log.Fatal(err)
	}
	if err := c.Quit(ctx); err != nil {
		log.Print(err)
	}
}

// Log the conversation with the server, for a "show details" pane. The
// password does not show: AUTH data is replaced by "****".
func ExampleOptions_logging() {
	ctx := context.Background()
	opt := &mailsubmit.Options{
		TLS:         mailsubmit.ImplicitTLS,
		Credentials: &sasl.Credentials{Username: "me@example.com", Password: "pw"},
		OnCommand:   func(line string) { log.Print("C: ", line) },
		OnReply:     func(line string) { log.Print("S: ", line) },
	}
	c, err := mailsubmit.Dial(ctx, "smtp.example.com:465", opt)
	if err != nil {
		var re *mailsubmit.ReplyError
		if errors.As(err, &re) && re.Code == 535 {
			log.Fatal("wrong user name or password")
		}
		log.Fatal(err)
	}
	c.Close()
}

// Send a feedback message with a crash report attached, in one call.
func ExampleSendMail() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	report := []byte("panic: runtime error: index out of range\n...") // e.g. from app/crash
	m := &mailmsg.Message{
		From:    &mail.Address{Name: "Notes app", Address: "me@example.com"},
		To:      []*mail.Address{{Address: "feedback@example.org"}},
		Subject: "Crash report",
		Text:    "The app crashed while saving. The report is attached.",
		Attachments: []*mailmsg.Part{
			{Filename: "crash.txt", ContentType: "text/plain; charset=utf-8", Data: report},
		},
	}
	err := mailsubmit.SendMail(ctx, "smtp.example.com:465", &mailsubmit.Options{
		Credentials: &sasl.Credentials{Username: "me@example.com", Password: "app password"},
	}, m)
	if err != nil {
		log.Print(err)
	}
}
