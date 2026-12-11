package dom

// ErrorCode names the DOMException a failed operation maps to. The
// bindings throw a DOMException whose name is [ErrorCode.Name].
type ErrorCode uint8

// Error codes. The zero ErrorCode is not a valid code.
const (
	_                ErrorCode = iota
	HierarchyRequest           // "HierarchyRequestError": pre-insert, replace, adopt validity
	NotFound                   // "NotFoundError": child is not a child of the parent
	NotSupported               // "NotSupportedError": e.g. createCDATASection in an HTML document
	InvalidCharacter           // "InvalidCharacterError": bad name or token
	Namespace                  // "NamespaceError": bad qualified name / namespace pair
	InUseAttribute             // "InUseAttributeError": Attr owned by another element
	InvalidState               // "InvalidStateError": event already dispatching, zero value used
	IndexSize                  // "IndexSizeError": CharacterData offset past length
	Syntax                     // "SyntaxError": selector or token syntax
	WrongDocument              // "WrongDocumentError" (legacy; Range later)
	QuotaExceeded              // "QuotaExceededError": a [Limits] bound was hit
	WrongAgent                 // Go-API misuse: nodes of two agents mixed; never reachable from JS
	TypeError                  // not a DOMException: the bindings throw a JS TypeError
)

// Name returns the DOMException name for c, such as "HierarchyRequestError",
// or "" for the zero code and for TypeError. WrongAgent maps to
// "InvalidStateError".
func (c ErrorCode) Name() string { panic("unimplemented") }

// Error is the error type every fallible operation in this package
// returns. Compare with errors.Is against the Err* sentinels, which match
// any *Error with the same Code.
type Error struct {
	Code ErrorCode
	// Op is the DOM operation, such as "insertBefore".
	Op string
	// Msg is a human-readable detail for consoles; not stable.
	Msg string
}

// Error implements error.
func (e *Error) Error() string { panic("unimplemented") }

// Is reports whether target is an *Error with the same Code.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && e != nil && t.Code == e.Code
}

// Sentinels for errors.Is.
var (
	ErrHierarchyRequest = &Error{Code: HierarchyRequest}
	ErrNotFound         = &Error{Code: NotFound}
	ErrNotSupported     = &Error{Code: NotSupported}
	ErrInvalidCharacter = &Error{Code: InvalidCharacter}
	ErrNamespace        = &Error{Code: Namespace}
	ErrInUseAttribute   = &Error{Code: InUseAttribute}
	ErrInvalidState     = &Error{Code: InvalidState}
	ErrIndexSize        = &Error{Code: IndexSize}
	ErrSyntax           = &Error{Code: Syntax}
	ErrQuotaExceeded    = &Error{Code: QuotaExceeded}
	ErrWrongAgent       = &Error{Code: WrongAgent}
	ErrTypeError        = &Error{Code: TypeError}
)
