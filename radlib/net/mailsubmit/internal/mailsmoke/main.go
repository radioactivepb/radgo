// Command mailsmoke is the real-server smoke test of net/mailsubmit and
// net/mailmsg for the 0.3 smoke kit. It asks for a password (not
// echoed), connects to a submission server, prints the extensions the
// server announces over TLS and sends one rich test message to the
// account itself (or to -to):
//
//	go run ./radlib/net/mailsubmit/internal/mailsmoke -server smtp.gmail.com:587 -user me@gmail.com
//
// The message has the subject "Grüße 👋 你好 #18", the sender name
// "Zoë Tester", a text and an HTML body with bold text and a small
// coloured square shown inside the text (an inline PNG), an attachment
// "Résumé 2026.txt" that reads "café ✓", and a PNG attachment.
//
// Flags: -server host[:port] (port 587 with STARTTLS by default, 465 for
// implicit TLS), -user, -to, -tls default|starttls|implicit, -mech to
// force a SASL mechanism, -v to print the whole conversation (AUTH data
// shows as "****"). With stdin not a terminal, the password is read as
// the first line of stdin.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/mail"
	"os"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/auth/sasl"
	"git.radon.win/radon/radgo/radlib/net/mailmsg"
	"git.radon.win/radon/radgo/radlib/net/mailsubmit"
	"git.radon.win/radon/radgo/radlib/sys/term"
)

func main() {
	server := flag.String("server", "", "submission server, host[:port]")
	user := flag.String("user", "", "account name (usually the address)")
	to := flag.String("to", "", "recipient; empty means -user")
	mode := flag.String("tls", "default", "TLS mode: default, starttls or implicit")
	mech := flag.String("mech", "", "force a SASL mechanism, such as PLAIN or LOGIN")
	verbose := flag.Bool("v", false, "print the conversation with the server")
	flag.Parse()
	if *server == "" || *user == "" {
		flag.Usage()
		os.Exit(2)
	}
	if *to == "" {
		*to = *user
	}
	if err := run(*server, *user, *to, *mode, *mech, *verbose); err != nil {
		fmt.Fprintln(os.Stderr, "FAILED:", err)
		os.Exit(1)
	}
	fmt.Println("sent")
}

func run(server, user, to, mode, mech string, verbose bool) error {
	pw, err := password()
	if err != nil {
		return err
	}
	o := &mailsubmit.Options{
		Credentials: &sasl.Credentials{Username: user, Password: pw},
		Mechanism:   mech,
	}
	switch mode {
	case "default":
	case "starttls":
		o.TLS = mailsubmit.StartTLS
	case "implicit":
		o.TLS = mailsubmit.ImplicitTLS
	default:
		return fmt.Errorf("unknown -tls %q", mode)
	}
	// Keep the last EHLO reply, which is the one over TLS.
	var ehlo []string
	inEHLO := false
	o.OnCommand = func(l string) {
		inEHLO = strings.HasPrefix(l, "EHLO ")
		if inEHLO {
			ehlo = nil
		}
		if verbose {
			fmt.Println("C:", l)
		}
	}
	o.OnReply = func(l string) {
		if inEHLO && len(l) > 4 {
			ehlo = append(ehlo, l[4:])
		}
		if verbose {
			fmt.Println("S:", l)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, err := mailsubmit.Dial(ctx, server, o)
	if err != nil {
		return err
	}
	defer c.Close()
	if st, ok := c.TLSConnectionState(); ok {
		fmt.Printf("connected with %s\n", tls.VersionName(st.Version))
	}
	if len(ehlo) > 1 {
		fmt.Println("extensions:", strings.Join(ehlo[1:], ", "))
	}
	m, err := message(user, to)
	if err != nil {
		return err
	}
	if err := c.SendMessage(ctx, m); err != nil {
		return err
	}
	return c.Quit(ctx)
}

// password reads the password without echo from a terminal, else as the
// first line of stdin.
func password() (string, error) {
	var pw string
	if term.IsTerminal(os.Stdin) {
		fmt.Fprint(os.Stderr, "Password: ")
		b, err := term.ReadPassword(os.Stdin)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		pw = string(b)
	} else {
		l, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		pw = strings.TrimRight(l, "\r\n")
	}
	if pw == "" {
		return "", errors.New("no password given")
	}
	return pw, nil
}

// square returns a size×size PNG of one colour.
func square(size int, c color.Color) ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	err := png.Encode(&b, img)
	return b.Bytes(), err
}

func message(user, to string) (*mailmsg.Message, error) {
	dot, err := square(12, color.RGBA{0x1a, 0x73, 0xe8, 0xff})
	if err != nil {
		return nil, err
	}
	pic, err := square(64, color.RGBA{0xe8, 0x45, 0x1a, 0xff})
	if err != nil {
		return nil, err
	}
	_, domain, _ := strings.Cut(user, "@")
	cid, err := mailmsg.GenerateID(domain)
	if err != nil {
		return nil, err
	}
	now := time.Now().Format("Jan 2 15:04")
	return &mailmsg.Message{
		From:    &mail.Address{Name: "Zoë Tester", Address: user},
		To:      []*mail.Address{{Address: to}},
		Subject: "Grüße 👋 你好 #18",
		Text:    "radgo #18 smoke test, sent " + now + ".\nThe HTML part has bold text and a small blue square.\n",
		HTML: `<p>radgo #18 smoke test, sent ` + now + `.</p>` +
			`<p>This is <b>bold</b>, and here is a small blue square: ` +
			`<img src="cid:` + cid + `" alt="square" width="12" height="12"> inside the text.</p>`,
		Inline: []*mailmsg.Part{{ContentID: cid, ContentType: "image/png", Filename: "square.png", Data: dot}},
		Attachments: []*mailmsg.Part{
			{Filename: "Résumé 2026.txt", ContentType: "text/plain; charset=utf-8", Data: []byte("café ✓\n")},
			{Filename: "orange.png", ContentType: "image/png", Data: pic},
		},
	}, nil
}
