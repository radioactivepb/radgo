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
// Looking for an HTTP client? This is not one. Use net/http with
// [git.radon.win/radon/radgo/radlib/net/httpcache] and
// [git.radon.win/radon/radgo/radlib/net/cookiejar]; the httpcache package
// documentation has the recipe ("An HTTP client for an application").
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented. Only the types and
// their small helpers (NewUrgency, Tainting.Escalate, Referrer.Header),
// the header rules (ParseAllowList, ParseMaxAge, IsBadPort) and Client exist;
// the loader that runs a fetch is designed (DESIGN.md) but not written, so
// this package cannot load anything yet. Do not use it in applications.
//
// Origins, sites and how they compare come from
// [git.radon.win/radon/radgo/radlib/internal/sketch/web/origin], whose package documentation
// is the canonical explanation of those terms; this package only uses
// them.
//
// # When to use it
//
// It is for loading what a web page asks for: documents, subresources,
// fetch() and XMLHttpRequest, worker scripts, WebSocket handshakes. The
// result is what the page may see: a cross-origin no-cors image comes back
// opaque (status 0, no headers, no body) while the image decoder still
// reads the bytes through [Response.Internal].
//
// Do not use it as a general HTTP client. A program that calls an API, a
// crawler or a downloader wants net/http (with net/cookiejar and
// net/httpcache if needed, as net/httpcache's package documentation
// shows): it has no page origin, so CORS, tainting and
// Referrer-Policy would only get in its way. The loader will not be an
// http.RoundTripper for the same reason; net/http sits below the
// [Network] seam.
//
// # Quick start
//
// What works today: describe the page with a [Client], and parse the CORS
// response headers a preflight returns.
//
//	client := fetch.NewClient(pageURL) // pageURL: the page's *url.URL
//	_ = client.Policy()                // the zero container until SetPolicy
//	methods, ok := fetch.ParseAllowList(resp.Header.Values("Access-Control-Allow-Methods"))
//	if !ok {
//		return errors.New("bad Access-Control-Allow-Methods")
//	}
//	maxAge, ok := fetch.ParseMaxAge(resp.Header.Values("Access-Control-Max-Age"))
//	if !ok {
//		maxAge = 5 // the Fetch Standard's default, in seconds
//	}
//	if fetch.IsBadPort(6667) {
//		// refused for http and https URLs
//	}
//
// The planned flow (DESIGN.md): a loader built from [Options] creates a
// [Request] for a Client, applying the Fetch defaults, and returns a
// [Response] when the response headers have arrived; the body streams
// after that. A request to another origin in [ModeCORS] then gives
// [TypeCORS] with only the CORS-safelisted and exposed headers, a
// same-origin request gives [TypeBasic], and a [ModeNoCORS] request to
// another origin gives [TypeOpaque] with a nil Body.
//
// # Requests and responses
//
// [Request] carries the Fetch Standard's request fields; [Response] is the
// filtered view of the response and [Response.Internal] the unfiltered
// [InternalResponse]. A failed fetch will return a [*NetworkError]. Its
// Reason is for devtools and logs only: the Fetch Standard shows script a
// single opaque TypeError for every network error.
//
// The loader will never let net/http follow a redirect: each hop runs the
// checks again (CORS, the tainted origin, the referrer, cookies,
// Sec-Fetch-*), at most [Limits.MaxRedirects] times. It will work on a
// copy of the Request, so the same Request can be fetched again when its
// Body is nil or replayable ([Body.Source]).
//
// # Concurrency
//
// The loader will be safe for concurrent use, and its [Hooks] will run
// concurrently across fetches, so hook functions must be safe for
// concurrent use too. A [Client]'s fields are fixed after construction;
// its policy container is replaced atomically ([Client.SetPolicy]).
// [Request], [Response], [Body] and [Header] values are not safe for
// concurrent use: one goroutine owns each. ParseAllowList, ParseMaxAge and
// IsBadPort are safe for concurrent use.
//
// # Not yet implemented
//
// The loader itself and everything it does. After it, these parts are
// designed (DESIGN.md in the source directory) and come in later changes;
// the fields that will configure them are accepted and ignored until then:
//
//   - mixed content blocking and upgrades, and upgrade-insecure-requests;
//   - opaque response blocking (ORB) and [Hooks.ORBScript];
//   - Content-Encoding decoding (net/httpencoding);
//   - HTTP authentication ([Options.Auth], [Hooks.Authenticate]),
//     certificate exceptions ([Options.Certs]) and HSTS ([Options.HSTS]);
//   - the connection pool per partition and its socket caps
//     ([Limits.MaxSockets], MaxPerHost, MaxTransports);
//   - parsing and enforcing COEP, COOP and CORP ([COEP], [COOP], [CORP]
//     are the parsed forms).
//
// # Status
//
// Experimental: the types follow the reviewed design and may still change
// while the loader, web/csp, the document model and the JavaScript
// bindings are built on them. Until the loader works the package is a
// sketch under internal/sketch, not public API; it moves to web/fetch
// then (API.md, "Stability and experimental packages").
package fetch
