// Package fetch is the request loader of a web browser: the WHATWG Fetch
// Standard's "fetch" and "main fetch" algorithms over Go's net/http. It
// sends a request on behalf of a page (a [Client]) and applies the web's
// security rules on every hop: request modes and credentials modes,
// redirects with method rewriting and header stripping, response tainting
// and the filtered views a page may see, CORS with the preflight and its
// cache, Referrer-Policy, the Origin and Sec-Fetch-* request headers,
// cookies through net/cookiejar with SameSite and partition context, and
// the HTTP cache through net/httpcache.
//
// EXPERIMENTAL, WORK IN PROGRESS: the API may still change and it is not ready for use in applications.
//
// Origins, sites and how they compare come from
// [git.radon.win/radon/radlib-go/web/origin], whose package documentation
// is the canonical explanation of those terms; this package only uses
// them.
//
// # When to use it
//
// Use it to load what a web page asks for: documents, subresources,
// fetch() and XMLHttpRequest, worker scripts, WebSocket handshakes. The
// result is what the page may see: a cross-origin no-cors image comes back
// opaque (status 0, no headers, no body) while the image decoder still
// reads the bytes through [Response.Internal].
//
// Do not use it as a general HTTP client. A program that calls an API, a
// crawler or a downloader wants net/http (with net/cookiejar and
// net/httpcache if needed): it has no page origin, so CORS, tainting and
// Referrer-Policy would only get in its way. [Fetcher] is not an
// http.RoundTripper for the same reason; net/http sits below the
// [Network] seam.
//
// # Quick start
//
// A Client describes the page making the request; [Fetcher.NewRequest]
// applies the Fetch defaults; [Fetcher.Fetch] returns when the response
// headers have arrived and the body streams after that.
//
//	f := fetch.New(&fetch.Options{UserAgent: "Mozilla/5.0 (demo)"})
//	client := fetch.NewClient(pageURL) // pageURL: the page's *url.URL
//	req, err := f.NewRequest("https://api.example/data.json", client)
//	if err != nil {
//		return err // the URL did not parse
//	}
//	req.Mode = fetch.ModeCORS // what fetch() uses
//	resp, err := f.Fetch(ctx, req)
//	if err != nil {
//		return err // a *fetch.NetworkError: CORS failure, DNS, ...
//	}
//	defer resp.Close()
//	body, err := io.ReadAll(resp.Body)
//
// api.example is another origin, so its server must answer with
// Access-Control-Allow-Origin; resp.Type is then [TypeCORS] and resp.Header
// holds only the CORS-safelisted and exposed headers. A same-origin request
// gives [TypeBasic]. A [ModeNoCORS] request to another origin gives
// [TypeOpaque] with a nil Body, and only the loader reads
// resp.Internal.Body.
//
// # Requests and responses
//
// [Request] carries the Fetch Standard's request fields; [Response] is the
// filtered view of the response and [Response.Internal] the unfiltered
// [InternalResponse]. A failed fetch returns a [*NetworkError]. Its Reason
// is for devtools and logs only: the Fetch Standard shows script a single
// opaque TypeError for every network error.
//
// Fetch never lets net/http follow a redirect: each hop runs the checks
// again (CORS, the tainted origin, the referrer, cookies, Sec-Fetch-*), at
// most [Limits.MaxRedirects] times. Fetch never modifies the Request it is
// given: it works on a copy, so the same Request can be fetched again when
// its Body is nil or replayable ([Body.Source]).
//
// # Concurrency
//
// [Fetcher] is safe for concurrent use, and its [Hooks] run concurrently
// across fetches, so hook functions must be safe for concurrent use too. A
// [Client]'s fields are fixed after construction; its policy container is
// replaced atomically ([Client.SetPolicy]). [Request], [Response], [Body]
// and [Header] values are not safe for concurrent use: one goroutine owns
// each. Callbacks.ProcessRedirect and ProcessResponse run on the goroutine
// that called Fetch; ProcessEndOfBody runs on the goroutine that reads the
// body to EOF, which may be another one.
//
// # Not yet implemented
//
// This is the core of the package. These parts are designed (DESIGN.md in
// the source directory) and come in later changes; the fields that will
// configure them are accepted and ignored until then:
//
//   - mixed content blocking and upgrades, and upgrade-insecure-requests;
//   - opaque response blocking (ORB) and [Hooks.ORBScript];
//   - Content-Encoding decoding (net/httpencoding): Fetch sends no
//     Accept-Encoding, so servers answer with the identity coding, and a
//     body a server encodes anyway is delivered as received;
//   - HTTP authentication ([Options.Auth], [Hooks.Authenticate]): a 401 or
//     407 response is returned to the caller; certificate exceptions
//     ([Options.Certs]); HSTS ([Options.HSTS]);
//   - the connection pool per partition and its socket caps
//     ([Limits.MaxSockets], MaxPerHost, MaxTransports): the default Network
//     is one shared transport;
//   - COEP and COOP beyond parsing ([ParseCOEP], [ParseCOOP]); CORP is
//     enforced.
//
// # Status
//
// Experimental: the API follows the reviewed design and may still change
// while web/csp, the document model and the JavaScript bindings are built
// on it.
package fetch
