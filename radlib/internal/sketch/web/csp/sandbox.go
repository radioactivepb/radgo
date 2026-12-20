package csp

// SandboxAllow is a set of HTML sandbox allow-* tokens. The zero value
// allows nothing, the most restrictive sandbox.
type SandboxAllow uint16

// Sandbox tokens (HTML "parse a sandboxing directive").
const (
	AllowDownloads SandboxAllow = 1 << iota
	AllowForms
	AllowModals
	AllowOrientationLock
	AllowPointerLock
	AllowPopups
	AllowPopupsToEscapeSandbox
	AllowPresentation
	AllowSameOrigin
	AllowScripts
	AllowTopNavigation
	AllowTopNavigationByUserActivation
	AllowTopNavigationToCustomProtocols
	AllowStorageAccessByUserActivation
)

// ParseSandboxTokens returns the allow-* tokens present in tokens, matched
// ASCII case-insensitively. Unknown tokens are ignored, as HTML does.
func ParseSandboxTokens(tokens []string) SandboxAllow { panic("unimplemented") }

// Has reports whether every token in t is allowed.
func (a SandboxAllow) Has(t SandboxAllow) bool { return a&t == t }

// String returns the tokens separated by spaces, in the order above.
func (a SandboxAllow) String() string { panic("unimplemented") }
