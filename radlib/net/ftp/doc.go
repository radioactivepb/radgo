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
// ListLines and NameList return the server's lines as they are. A download
// closed before its end is given up with ABOR, and the Conn goes on to the
// next command whatever the server answers; ProFTPD over TLS 1.2 now and
// then ends the session even so, and the Conn then reports it.
//
// Not supported: ASCII-mode file transfers (line end conversion), MLSD
// machine listings (they need a data connection, which Cmd does not open;
// MLST, the facts of one file, works with Cmd), REST with STOR, and the
// Telnet IAC escaping of RFC 959 (a path containing byte 0xFF is sent as it
// is).
//
// # Security
//
// Without TLS, FTP sends the password and all data in clear text: use
// [ExplicitTLS] or [ImplicitTLS] for anything private. Dial refuses to send a
// named user's password or an account that way, except to a loopback address, with
// [ErrInsecureAuth] unless [Options.AllowInsecureAuth] is set. With TLS, data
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
// A download can end early without an error: crypto/tls reports a TCP
// close at a record boundary like a TLS close_notify, and many FTP
// servers send none, so an attacker on the path can cut a TLS data
// connection short, and the server may still answer 226 since it wrote
// everything. Plain FTP has the same weakness. Check the length with
// [Conn.Size] when it matters.
//
// In active mode, the client accepts exactly one data connection, and only
// from the control connection's server. A connection from any other
// address fails the transfer and closes the Conn, so active mode is for
// trusted networks (EPRT and PORT travel in clear text without TLS). A server that cannot connect usually answers 425
// on the control connection; that reply ends the wait for the data
// connection. [Conn.Close] may be called from another goroutine to stop
// a call that waits on a silent server. A [Conn.Retrieve] reader's Close
// may also be called from another goroutine to abort a blocked Read.
//
// A server reply the client did not ask for, such as a 1xx reply to a
// command that has no data transfer, makes the Conn unusable (its next
// call returns an error matching [ErrClosed]) rather than read later replies out of step.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Tried on Linux against vsftpd 3.0.5, ProFTPD
// 1.3.8b and Pure-FTPd 1.0.50 on loopback: plain and explicit TLS (1.2 and
// 1.3) with each, implicit TLS with vsftpd and ProFTPD, vsftpd and ProFTPD
// requiring the data connections to resume the control connection's
// session, passive and active mode, odd file names, large files, resumed,
// abandoned and refused transfers, and compared with curl 8.5.0 and lftp
// 4.9.2. Not tried: other servers (IIS, FileZilla Server), Windows or
// macOS against a real server, IPv6 against a real server, and a real
// network with NAT or a firewall between.
package ftp
