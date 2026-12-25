// Package mailsubmit is an SMTP client for message submission (RFC
// 6409): it connects to a mail provider on port 587 (STARTTLS, RFC 3207)
// or 465 (implicit TLS, RFC 8314), authenticates with SASL (RFC 4954)
// through auth/sasl, and sends messages. It is for apps that send mail
// through an account, such as a "Send feedback" button or a crash
// report; it is not for delivery to recipients' own servers on port 25.
//
// [Dial] connects, sets up TLS and logs in; the [Client] it returns
// sends any number of messages. [Client.SendMessage] sends a message
// built with net/mailmsg to its envelope (Bcc included), and [SendMail]
// does Dial, SendMessage and Quit in one call. [Client.Send] takes the
// envelope and a raw message:
//
//	c, err := mailsubmit.Dial(ctx, "smtp.example.com", &mailsubmit.Options{
//		Credentials: &sasl.Credentials{Username: "me@example.com", Password: pw},
//	})
//	if err != nil {
//		return err
//	}
//	defer c.Close()
//	err = c.Send(ctx, "me@example.com", []string{"you@example.org"}, msg, nil)
//	if err != nil {
//		return err
//	}
//	return c.Quit(ctx)
//
// The zero [TLSMode] is safe: implicit TLS on port 465 and required
// STARTTLS on any other port. There is no mode that uses STARTTLS only
// when the server offers it, since an attacker on the path can remove
// the offer; plain text must be asked for by name with [NoTLS].
//
// Supported extensions: PIPELINING (RFC 2920), SIZE (RFC 1870), 8BITMIME
// (RFC 6152), SMTPUTF8 (RFC 6531), ENHANCEDSTATUSCODES (RFC 2034 and RFC
// 3463) and AUTH with PLAIN, LOGIN, CRAM-MD5, XOAUTH2 and OAUTHBEARER.
// For OAuth, [Options.TokenSource] takes an auth/oauth2 TokenSource and
// Dial asks it for a fresh access token. Connections go through
// [Options.Dial], so a SOCKS dialer such as net/socks's
// Dialer.DialContext can carry them.
//
// A reply the command did not expect is a *[ReplyError] with the code,
// the enhanced code and the text; a refused recipient makes Send return
// a *[RecipientError] and send nothing. Network, TLS and context errors
// are returned wrapped.
//
// Not supported: delivery on port 25 (MX lookup, MTA-STS, DANE), DSN
// (RFC 3461), CHUNKING and BINARYMIME (RFC 3030), REQUIRETLS (RFC 8689),
// partial sends to the recipients that were accepted, and connection
// pools (open one Client for each message stream).
//
// # Security
//
// Credentials are only sent over TLS, or in plain text to a loopback
// address (reached with the default dialer) or when
// [Options.AllowInsecureAuth] is set; without TLS, CRAM-MD5 is preferred
// when the server offers it. TLS certificates are checked with crypto/tls's defaults against
// the system roots. After STARTTLS, any data the server sent along with
// its reply is refused (it arrived before TLS, so an attacker could have
// added it), and EHLO is asked again over TLS. Addresses and the EHLO
// name with control characters, spaces, '<' or '>' are refused, so an
// argument cannot add a command or parameter. The message data has its
// line ends made CRLF and its leading dots doubled, so a bare LF or CR
// in it cannot end the data early (the "SMTP smuggling" class of
// December 2023). Server replies are bounded by [Options.MaxReplySize]
// and must be well-formed; a malformed one makes the Client unusable.
// [Options.OnCommand] shows AUTH data as "****"; the error of a refused
// AUTH has no secrets in it, only the server's text.
//
// The EHLO name is "localhost" by default, so the machine's name and
// address are not sent to the provider.
//
// # Status
//
// Experimental: how a message is sent (Send, SendMessage, SendMail) may
// still change.
//
// Tried against Postfix 3.8.6 (with Cyrus SASL
// 2.1.28 and with Dovecot 2.3.21 authentication), Dovecot 2.3.21's
// submission server and aiosmtpd 1.4.6, each with STARTTLS and implicit
// TLS, beside swaks and curl: AUTH PLAIN, LOGIN and CRAM-MD5, XOAUTH2 and
// OAUTHBEARER with Keycloak 26.8.4 tokens checked by Dovecot, PIPELINING,
// SIZE, SMTPUTF8 and refusals. Not run against a hosted provider such as
// Gmail or Microsoft 365 (the internal/mailsmoke tool is for that).
package mailsubmit
