// Package webdav is a WebDAV client (RFC 4918, class 1 and 2): it lists,
// reads, writes, copies, moves, deletes and locks resources on a WebDAV
// server such as Nextcloud, ownCloud, Apache mod_dav, SabreDAV or
// WsgiDAV. The caldav and carddav packages below it build calendars
// (RFC 4791) and address books (RFC 6352) on top.
//
// # Quick start
//
//	c, err := webdav.New("https://cloud.example.com/remote.php/dav/files/me/",
//		&webdav.Options{Username: "me", Password: appPassword})
//	list, err := c.List(ctx, "Notes/")
//	for _, r := range list {
//		fmt.Println(r.Path, r.Size, r.ETag)
//	}
//	body, res, err := c.Get(ctx, "Notes/todo.md")
//	// ... read and close body, edit ...
//	etag, err := c.Put(ctx, "Notes/todo.md", bytes.NewReader(data),
//		&webdav.PutOptions{Cond: webdav.Conditions{IfMatch: res.ETag}})
//	if errors.Is(err, webdav.ErrPreconditionFailed) {
//		// someone else changed it since the Get: merge and try again
//	}
//
// # Paths
//
// Methods take a reference: a path relative to the endpoint
// ("Notes/todo.md"), an absolute path on the endpoint's server
// ("/remote.php/dav/files/me/Notes/todo.md") or a full URL. Paths are
// plain text; each segment is escaped on the way out, so "a b#1.txt" is
// a valid name. Resource.Path is a reference in the same form (the
// decoded absolute path, or the full URL when the resource is on another
// host), so it can be passed back. Collections end in "/".
//
// Hrefs in answers are resolved against the URL that answered,
// percent-decoded and compared with and without a final "/". Raw hrefs
// that are not valid URLs (unescaped spaces) are escaped first. An href
// whose decoded path would not name the same resource again (a "." or
// ".." segment, or "/" or NUL inside a segment, such as "%2e%2e" or
// "a%2Fb") is dropped from results.
//
// # Sync, locks, discovery and the fs.FS view
//
// Sync reads the changes to a collection since a token (RFC 6578). A
// server that cannot do that returns ErrNotDAV: compare the collection's
// CS:getctag, and the members' ETags from List, instead. Lock,
// RefreshLock and Unlock hold an exclusive write lock; pass Lock.Token
// in Conditions.LockToken to write, and name a locked collection in
// Conditions.LockPath to add a member to it. Quota reads RFC 4331 quota
// and CurrentUserPrincipal the RFC 5397 principal. DiscoverService finds
// a CalDAV or CardDAV server from an email address (RFC 6764). Client.FS
// gives a read-only fs.FS whose files support io.Seeker and io.ReaderAt
// through Range requests.
//
// # Authentication and where credentials go
//
// Options.Username and Password are sent with HTTP Basic authentication
// up front. Credentials (Basic, and Authorization, Cookie or
// Proxy-Authorization fields in Options.Header) go only to:
//
//   - the endpoint's origin (scheme, host and port), and
//   - an https URL on the same port whose host has the same registrable
//     domain as the endpoint (net/psl, private suffixes included, so
//     a.github.io and b.github.io differ), when the endpoint is https
//     too. iCloud needs this: the principal on caldav.icloud.com names a
//     home set on pNN-caldav.icloud.com. IP addresses match only their
//     own origin.
//
// Options.LimitAuthToEndpoint narrows this to the endpoint's own path and
// what is below it, on the endpoint's origin only. It is off by default,
// because it breaks iCloud.
//
// Requests to any other URL, including redirects, carry no credentials:
// those fields, and a "user:password@" in the URL, are removed even from
// a request given to Do. A redirect from https to http is never followed.
// New refuses credentials over plain http to a host other than
// "localhost" or a loopback IP with ErrInsecureAuth unless
// Options.AllowInsecureAuth is set, and Do refuses the ones its request
// brings. Host names with non-ASCII letters are compared and sent in
// their ASCII (Punycode) form. A password in a URL is shown as "xxxxx" in
// error messages.
//
// Members of an answer whose href is on an origin that would not get the
// credentials are dropped from results, so a server cannot point the
// Client at a third party.
//
// Other schemes, such as OAuth bearer tokens (Google), come from the
// http.Client's Transport (auth/oauth2.Transport), which keeps its own
// stricter same-origin rule. Digest and NTLM are not built in; wrap an
// http.RoundTripper for them. What the Transport or a cookie Jar in
// Options.Client adds follows their own rules, not the ones above.
//
// # Redirects
//
// The Client follows 301, 302, 307 and 308 itself, keeping the method
// and body, because net/http turns a redirected PROPFIND into a GET
// (Nextcloud answers PROPFIND on /.well-known/caldav with 301). A 303 is
// followed for GET and HEAD only. A redirect that is not followed comes
// back as a *StatusError: 303 for another method, https to http, and a
// request whose body cannot be sent again (Put with a streamed reader).
//
// A redirect may lead to any host. Each hop is checked by itself against
// the rule above: a hop to a URL that does not get credentials is still
// sent, but without them. The method, the body (a file being Put, too)
// and every other field do go there: the rest of Options.Header, fields
// set on a request given to Do, lock tokens and Destination. So keep
// secrets such as an API key out of other fields, or set
// Options.MaxRedirects to a negative value to follow no redirects.
//
// # Limits
//
// XML answers are read with encoding/xml (no DTD expansion), bounded by
// Options.MaxResponseSize, MaxResponses, MaxPropSize and MaxDepth. Going
// over returns an error wrapping ErrTooLarge. Error bodies are read up
// to 64 KiB for their DAV:error condition. File bodies from Get are not
// limited; the caller reads them.
//
// # Errors
//
// Unexpected statuses come back as *StatusError, which errors.Is maps to
// ErrNotFound (also fs.ErrNotExist), ErrExists, ErrPreconditionFailed,
// ErrLocked, ErrUnauthorized, ErrForbidden, ErrInsufficientStorage,
// ErrSyncTokenInvalid and ErrNotDAV. A 207 answer to a write (Apache
// also answers 424) that names failures is a *MultiStatusError.
//
// # Servers differ
//
// Some servers do less than RFC 4918 asks. nginx's dav module ignores
// If-Match and If-None-Match on writes, sends no getetag in listings and
// has no PROPPATCH (ErrNotDAV). The drive of Cyrus creates missing
// parent collections and does not keep dead properties. A server that
// ignores If-Match on GET (Radicale, Xandikos) cannot make GetRange
// return another version: it compares the answer's ETag too.
//
// # Retries, proxies and large downloads
//
// Writes are not retried, because they are not idempotent in general.
// An app can wrap a whole sync pass in net/retry.Do. The system proxy
// is the http.Client's business: http.ProxyFromEnvironment by default,
// net/sysproxy for the desktop's settings. For large files with resume,
// net/download takes the same http.Client and an Authorization header.
//
// # Concurrency
//
// A Client is safe for concurrent use.
//
// # Not supported
//
// Digest and NTLM authentication, ACL (RFC 3744) beyond reading
// properties, SEARCH (RFC 5323), vendor chunked uploads, and shared
// (non-exclusive) locks. Client.Do is the escape hatch for anything
// else.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Tried against Apache mod_dav 2.4.58, nginx
// 1.24.0 (with the dav_ext 3.0.0 module), WsgiDAV 4.4.1, the drive of
// Cyrus IMAP 3.8.2 and SabreDAV 1.8.12 (2015), with curl 8.5.0 and
// cadaver 0.24 for comparison. Not tried against Nextcloud, ownCloud,
// current SabreDAV (4.x), SharePoint or any hosted service;
// DiscoverService's DNS lookups only with a fake resolver.
package webdav
