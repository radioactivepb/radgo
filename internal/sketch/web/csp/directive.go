package csp

// DirectiveName identifies a directive. Directive names are ASCII
// case-insensitive; [LookupDirective] maps text to a DirectiveName.
type DirectiveName uint8

// Directive names. The zero value, DirectiveUnknown, is any name this
// package does not implement; such directives are kept in the policy (for
// serialization) and have no effect, as the spec requires.
const (
	DirectiveUnknown DirectiveName = iota

	// Fetch directives (CSP3 section 6.1).
	ChildSrc
	ConnectSrc
	DefaultSrc
	FontSrc
	FrameSrc
	ImgSrc
	ManifestSrc
	MediaSrc
	ObjectSrc
	ScriptSrc
	ScriptSrcElem
	ScriptSrcAttr
	StyleSrc
	StyleSrcElem
	StyleSrcAttr
	WorkerSrc

	// Document directives (6.3).
	BaseURI
	Sandbox

	// Navigation directives (6.4).
	FormAction
	FrameAncestors

	// Reporting directives (6.5).
	ReportURI
	ReportTo

	// Directives defined elsewhere.
	UpgradeInsecureRequests // Upgrade Insecure Requests
	BlockAllMixedContent    // Mixed Content (deprecated); exposed as a flag only

	// Recognised and inert (out of scope; WarnNotSupported).
	RequireTrustedTypesFor // Trusted Types
	TrustedTypes           // Trusted Types
	WebRTC                 // CSP3 6.2 webrtc

	numDirectives
)

// LookupDirective returns the directive for an ASCII case-insensitive
// name, or DirectiveUnknown.
func LookupDirective(name string) DirectiveName { panic("unimplemented") }

// String returns the lowercase directive name ("script-src-elem"), or ""
// for DirectiveUnknown.
func (d DirectiveName) String() string { panic("unimplemented") }

// IsFetchDirective reports whether d is one of the fetch directives,
// whose value is a source list and which take part in the fallback lists.
func (d DirectiveName) IsFetchDirective() bool { return d >= ChildSrc && d <= WorkerSrc }

// Directive is one directive of a policy: a name and its value tokens, and
// for source-list directives the parsed [SourceList]. A Directive obtained
// from a [Policy] shares its storage with the policy; the accessors return
// copies of slices.
type Directive struct {
	name    DirectiveName
	rawName string   // lowercased, as written
	value   []string // the value tokens as split, including invalid ones
	sources SourceList
}

// Name returns the directive's name, or DirectiveUnknown.
func (d Directive) Name() DirectiveName { return d.name }

// RawName returns the lowercased name as written, which is the only name
// an unknown directive has.
func (d Directive) RawName() string { return d.rawName }

// Value returns a copy of the value tokens as written, invalid source
// expressions included.
func (d Directive) Value() []string { panic("unimplemented") }

// Sources returns the parsed source list of a fetch directive, base-uri,
// form-action or frame-ancestors (whose grammar is the ancestor subset:
// schemes, hosts and 'self'). For other directives it returns the zero
// SourceList, which matches nothing.
func (d Directive) Sources() SourceList { return d.sources }

// String returns the directive's serialization: the name and the value
// tokens joined by U+0020.
func (d Directive) String() string { panic("unimplemented") }

// FallbackList implements "get fetch directive fallback list": the
// directives consulted for an effective directive, most specific first,
// including the directive itself. script-src-elem gives script-src-elem,
// script-src, default-src; worker-src gives worker-src, child-src,
// script-src, default-src; frame-src gives frame-src, child-src,
// default-src; and so on. It returns nil for directives without a fallback
// list (default-src, child-src, script-src, style-src and the non-fetch
// directives). frame-ancestors never falls back to default-src.
func FallbackList(effective DirectiveName) []DirectiveName { panic("unimplemented") }

// Destination is a Fetch request destination. Its values are those of
// web/fetch's Destination (a string type too), so conversion is a plain
// type conversion. Only the values CSP distinguishes are listed.
type Destination string

// Destinations that select an effective directive.
const (
	DestEmpty         Destination = "" // fetch(), XHR, EventSource, sendBeacon, ping: connect-src
	DestAudio         Destination = "audio"
	DestAudioWorklet  Destination = "audioworklet"
	DestDocument      Destination = "document" // top-level navigation; no fetch directive applies
	DestEmbed         Destination = "embed"
	DestFont          Destination = "font"
	DestFrame         Destination = "frame"
	DestIframe        Destination = "iframe"
	DestImage         Destination = "image"
	DestJSON          Destination = "json"
	DestManifest      Destination = "manifest"
	DestObject        Destination = "object"
	DestPaintWorklet  Destination = "paintworklet"
	DestReport        Destination = "report" // report-uri requests: never checked
	DestScript        Destination = "script"
	DestServiceWorker Destination = "serviceworker"
	DestSharedWorker  Destination = "sharedworker"
	DestStyle         Destination = "style"
	DestText          Destination = "text"
	DestTrack         Destination = "track"
	DestVideo         Destination = "video"
	DestWebIdentity   Destination = "webidentity"
	DestWorker        Destination = "worker"
	DestXSLT          Destination = "xslt"
)

// IsScriptLike reports whether d is a script-like destination (Fetch):
// audioworklet, paintworklet, script, serviceworker, sharedworker, worker.
// Nonces, integrity metadata and 'strict-dynamic' apply to requests with
// these destinations.
func (d Destination) IsScriptLike() bool { panic("unimplemented") }

// Initiator is a Fetch request initiator. Only the values CSP reads are
// listed; web/fetch's Initiator must carry the Fetch enum values for these
// (DESIGN.md, open question 3).
type Initiator string

// Initiators CSP distinguishes.
const (
	InitiatorNone      Initiator = ""
	InitiatorPrefetch  Initiator = "prefetch"
	InitiatorPrerender Initiator = "prerender"
)

// EffectiveDirective implements "get the effective directive for request":
// default-src for prefetch and prerender initiators, then by destination
// (empty, json, text, webidentity and unknown destinations give
// connect-src; image gives img-src; style gives style-src-elem; script,
// xslt and the worklets give script-src-elem; the workers give worker-src;
// and so on). It returns false for the report destination and for
// document, which no fetch directive governs (top-level navigations are
// checked by [List.ShouldBlockNavigationRequest] only).
func EffectiveDirective(r *Request) (DirectiveName, bool) { panic("unimplemented") }

// EffectiveDirectiveForInline implements "get the effective directive for
// inline checks": script-src-elem for InlineScript and InlineNavigation,
// script-src-attr, style-src-elem, style-src-attr. It returns false for
// the zero InlineType.
func EffectiveDirectiveForInline(t InlineType) (DirectiveName, bool) { panic("unimplemented") }
