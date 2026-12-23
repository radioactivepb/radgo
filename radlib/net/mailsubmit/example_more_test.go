package mailsubmit_test

import (
	"context"
	"log"
	"net/mail"
	"net/url"

	"git.radon.win/radon/radgo/radlib/auth/oauth2"
	"git.radon.win/radon/radgo/radlib/auth/sasl"
	"git.radon.win/radon/radgo/radlib/net/mailmsg"
	"git.radon.win/radon/radgo/radlib/net/mailsubmit"
	"git.radon.win/radon/radgo/radlib/net/socks"
)

// Send through Gmail with XOAUTH2. The token source refreshes the access
// token; a refresh token comes from a first sign-in with the device or
// loopback flow of auth/oauth2. (Not yet tested against a real server.)
func ExampleOptions_xoauth2() {
	ctx := context.Background()
	cfg := &oauth2.Config{
		ClientID: "your-client-id.apps.googleusercontent.com",
		TokenURL: "https://oauth2.googleapis.com/token",
		Scopes:   []string{"https://mail.google.com/"},
	}
	src := cfg.TokenSource(&oauth2.Token{RefreshToken: "stored refresh token"})
	m := &mailmsg.Message{
		From:    &mail.Address{Address: "me@gmail.com"},
		To:      []*mail.Address{{Address: "you@example.org"}},
		Subject: "Hello",
		Text:    "Sent with an OAuth token.",
	}
	err := mailsubmit.SendMail(ctx, "smtp.gmail.com", &mailsubmit.Options{
		Credentials: &sasl.Credentials{Username: "me@gmail.com"},
		TokenSource: src,
	}, m)
	if err != nil {
		log.Print(err)
	}
}

// Connect through a SOCKS5 proxy, such as Tor or an SSH dynamic forward.
// The host name is resolved by the proxy (socks5h).
func ExampleOptions_socks() {
	ctx := context.Background()
	proxy, _ := url.Parse("socks5h://127.0.0.1:1080")
	d, err := socks.NewDialer(proxy, nil)
	if err != nil {
		log.Fatal(err)
	}
	c, err := mailsubmit.Dial(ctx, "smtp.example.com:465", &mailsubmit.Options{
		Dial:        d.DialContext,
		Credentials: &sasl.Credentials{Username: "me@example.com", Password: "app password"},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	// c.SendMessage(ctx, m) ...
	c.Quit(ctx)
}
