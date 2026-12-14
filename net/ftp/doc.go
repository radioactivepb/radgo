// Package ftp is an FTP and FTPS client (RFC 959, RFC 2228 and RFC 4217
// for TLS, RFC 2428 for EPSV and EPRT, RFC 3659 for SIZE, MDTM and REST).
//
// [Dial] connects and logs in; the [Conn] it returns runs one command at
// a time: directory changes, listings, downloads, uploads, renames and
// deletes, plus [Conn.Cmd] for anything else (SITE, FEAT, NOOP).
//
//	c, err := ftp.Dial(ctx, "ftp.example.com", &ftp.Options{
//		User: "alice", Password: "s3cret", TLS: ftp.ExplicitTLS,
//	})
//	if err != nil {
//		return err
//	}
//	defer c.Close()
//	r, err := c.Retrieve(ctx, "pub/file.tar.gz", 0)
//	if err != nil {
//		return err
//	}
//	_, err = io.Copy(dst, r)
//	if cerr := r.Close(); err == nil {
//		err = cerr
//	}
//
// Transfers are binary (TYPE I); listings are sent as ASCII (TYPE A) and
// returned as lines. Data connections are passive by default (EPSV, then
// PASV when the server refuses EPSV), or active (EPRT, then PORT) with
// [Options.Active]. Connections go through [Options.Dial], so a SOCKS
// dialer such as net/socks's Dialer.DialContext can carry both the control
// and the passive data connections.
//
// A server reply that a command did not expect is returned as a
// *[ReplyError] with the reply code; network, TLS and context errors are
// returned wrapped.
//
// Not supported: ASCII-mode file transfers (line end conversion), MLSD and
// MLST machine listings (use Cmd, or parse List's lines), REST with STOR,
// and the Telnet IAC escaping of RFC 959 (a path containing byte 0xFF is
// sent as it is).
//
// # Security
//
// Without TLS, FTP sends the password and all data in clear text: use
// [ExplicitTLS] or [ImplicitTLS] for anything private. With TLS, data
// connections are protected too (PROT P), and a server that refuses that
// fails the login. Passive data connections go to the control
// connection's server, not to the address in the PASV reply (which a
// hostile server could point at another host), unless
// [Options.UsePASVAddress] is set. Paths and commands containing CR, LF or
// NUL are refused, so a caller's path cannot add a command. Server replies
// are bounded by [Options.MaxReplySize] and listings by
// [Options.MaxListSize]; file downloads are not bounded (wrap the reader
// in an io.LimitReader).
//
// # Status
//
// Experimental: contributed from gurl (radon/radlib-go PR #218) and
// reworked to a client API; tested against an in-process fake server
// only, not yet against vsftpd, ProFTPD or Pure-FTPd, and the TLS session
// reuse some servers require on data connections is untested.
package ftp
