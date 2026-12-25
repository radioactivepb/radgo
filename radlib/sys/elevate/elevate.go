package elevate

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/internal/privilege"
)

// HelperArg is the first argument Start gives the helper.
const HelperArg = privilege.HelperArg

// Limits and timeouts.
const (
	DefaultMaxMessage  = 64 << 10        // bytes in one frame, either way
	DefaultMaxArgs     = 4096            // bytes in Options.Args together
	DefaultIdleTimeout = 2 * time.Minute // the helper exits after this long without a call
	DefaultMaxLifetime = time.Hour       // the helper takes no new call after this long
)

// maxText caps error texts that cross the channel or come from pkexec.
const maxText = 1024

// protocolVersion is the channel's version; hello must match it exactly (else
// ErrVersion). A field added to hello needs no new version: a caller ignores
// the ones that it does not know.
const protocolVersion = 1

// helloTimeout (a variable for tests) is how long Start waits for the
// helper's first frame once no prompt can still be open.
var helloTimeout = 30 * time.Second

// unseenTimeout bounds the prompt and the helper's first frame together
// on Linux when /proc does not show whether pkexec has exec'd the helper.
var unseenTimeout = 10 * time.Minute

// writeTimeout bounds one frame write, so a caller that stops reading
// cannot keep a helper alive past its timeouts. A variable for tests.
var writeTimeout = 10 * time.Second

// graceTimeout is how long a helper whose caller went away lets its
// running handler finish before it exits, and how long Close waits. A
// variable for tests.
var graceTimeout = 5 * time.Second

// IsHelper reports whether args (os.Args) start a helper: args[1] is
// HelperArg. Call it first in main; see the package doc.
func IsHelper(args []string) bool { return privilege.IsHelper(args) }

// Options configures Start. Nil means all defaults.
type Options struct {
	// Path is the absolute path of the helper. Empty means the running
	// executable, resolved; on Linux it must still be the file that
	// started (a program replaced on disk since, by an update say, is
	// refused until it restarts). Never looked up in PATH. It must pass
	// the secure-location check (ErrInsecurePath).
	Path string
	// Args follow HelperArg. They are passed as an argument array, never
	// through a shell. At most 64, DefaultMaxArgs bytes together, each
	// non-empty and printable ASCII without space (pkexec shows them in
	// its dialog, where other text can be made to look like something
	// else). Send any other data over the channel in a Call.
	// The helper refuses them unless its Server.CheckArgs accepts them.
	Args []string
	// Prompt is an extra line in the macOS password dialog ("Pad needs to
	// stop another user's process."): valid UTF-8 without control,
	// format (but ZWNJ, ZWJ and the soft hyphen), private-use or
	// unassigned characters, at most 256 bytes. It is the app's own text shown in a
	// system dialog, so never put request data in it. Ignored on Linux
	// and Windows, whose dialogs show fixed text.
	Prompt string
	// Window is the HWND that owns the UAC dialog on Windows, so it opens
	// in front instead of flashing in the taskbar. Zero means none.
	Window uintptr
	// MaxMessage caps a frame either way, in bytes. Zero means
	// DefaultMaxMessage. A call is also kept within the helper's own
	// Server.MaxMessage (it says it in its first frame): a larger one
	// returns ErrTooLarge and the session goes on. Each call tells the
	// helper this limit, so a larger result comes back as a RemoteError
	// ("the result is too large") and the session goes on too.
	MaxMessage int
}

// Errors.
var (
	// ErrCancelled is returned when the user cancels the platform's
	// prompt. KDE Plasma's prompt is the exception: see ErrDenied.
	ErrCancelled = errors.New("elevate: the user cancelled the request")
	// ErrDenied is returned when the user is not authorized, the password
	// is not accepted or the session has no password prompt. On KDE
	// Plasma a prompt that the user cancels gives ErrDenied too: it does
	// not say that it was cancelled.
	ErrDenied       = errors.New("elevate: not authorized")
	ErrUnsupported  = errs.Unsupported("elevate: not supported on this system")
	ErrInsecurePath = errors.New("elevate: helper is in a location the user can change")
	ErrNotElevated  = errors.New("elevate: helper is not running with administrator rights")
	ErrUnsafeEnv    = errors.New("elevate: GODEBUG is set; the helper refuses to start")
	ErrTooLarge     = errors.New("elevate: message too large")
	ErrClosed       = errors.New("elevate: helper closed")
	// ErrVersion is returned by Start when the helper was built with a
	// version of this package whose channel this program does not speak,
	// such as after an update of only one of them. The user has answered the
	// prompt by then.
	ErrVersion = errs.Kind("elevate: the helper and the app were built with different versions of radgo", errProtocol)
)

// errProtocol is any frame that breaks the channel's rules.
var errProtocol = errors.New("elevate: protocol error")

// PathError says which file or folder failed the secure-location check
// and why ("owned by uid 1000", "writable by group", "on a nosuid
// mount"). It wraps ErrInsecurePath.
type PathError struct {
	Path   string
	Reason string
}

func (e *PathError) Error() string {
	return fmt.Sprintf("elevate: helper is in a location the user can change: %s: %s", e.Path, e.Reason)
}

// Unwrap returns ErrInsecurePath.
func (e *PathError) Unwrap() error { return ErrInsecurePath }

// RemoteError is a command's error as the helper reported it: text only,
// capped and with control characters removed.
type RemoteError struct {
	Cmd string
	Msg string
}

func (e *RemoteError) Error() string { return fmt.Sprintf("elevate: %s: %s", e.Cmd, e.Msg) }

// Caller is who asked for the helper, as the platform reports it:
// PKEXEC_UID on Linux, the real user ID before Serve's setuid on macOS,
// the pipe server's token user on Windows. It is informational only and
// never an authorization input: any program the user runs can start the
// helper once the user approves the prompt. It is not who the helper
// runs as; on Windows an administrator's account may differ from the
// user's, and then SID can be empty: that account is not always allowed
// to look into the user's process.
type Caller struct {
	UID int    // -1 on Windows, or when unknown
	SID string // "" on Linux and macOS, or when unknown
}

// checkOptions validates opt (SR0 M7 and the argument rules).
func checkOptions(opt *Options) (*Options, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	if o.Path != "" && (!filepath.IsAbs(o.Path) || filepath.Clean(o.Path) != o.Path ||
		!utf8.ValidString(o.Path) || strings.IndexFunc(o.Path, isHiddenArg) >= 0) {
		return nil, fmt.Errorf("elevate: Path %q is not a clean absolute path of visible characters", o.Path)
	}
	// pkexec shows the command line in its dialog: no control
	// characters, so the app cannot put misleading lines there.
	if err := checkArgs(o.Args); err != nil {
		return nil, err
	}
	if len(o.Prompt) > 256 || !utf8.ValidString(o.Prompt) || strings.IndexFunc(o.Prompt, isHiddenText) >= 0 {
		return nil, errors.New("elevate: Prompt must be valid UTF-8 of at most 256 bytes without control characters")
	}
	if o.MaxMessage < 0 || o.MaxMessage > 64<<20 {
		return nil, errors.New("elevate: MaxMessage must be between 0 and 64 MiB")
	}
	if o.MaxMessage == 0 {
		o.MaxMessage = DefaultMaxMessage
	}
	return &o, nil
}

// isControl reports control characters, line and paragraph separators,
// and format characters (bidi controls, zero-width spaces, tag
// characters), which can make text in a dialog read differently from
// what it is. ZWNJ, ZWJ and the soft hyphen are ordinary in text
// (Persian, emoji sequences) and pass.
func isControl(r rune) bool {
	switch {
	case r == 0x200C, r == 0x200D, r == 0x00AD:
		return false
	case unicode.IsControl(r), r == 0x2028, r == 0x2029, unicode.Is(unicode.Cf, r):
		return true
	}
	return false
}

// isHiddenText reports characters refused in Options.Prompt: those of
// isControl, private-use and unassigned code points (a newer text
// engine may draw them as anything, or as format characters), and the
// default-ignorable code points outside category Cf (combining
// grapheme joiner, Hangul fillers). Variation selectors pass: emoji
// need them, and the Prompt is the app's own prose.
func isHiddenText(r rune) bool {
	if isControl(r) || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) {
		return true
	}
	return r != 0x200C && r != 0x200D && r != 0x00AD && !unicode.IsGraphic(r)
}

// checkArgs applies the argument rules of Options.Args. Start and Serve
// both use it: any program can run pkexec on the helper directly.
func checkArgs(args []string) error {
	if len(args) > 64 {
		return errors.New("elevate: more than 64 arguments")
	}
	n := 0
	for _, a := range args {
		if !plainArg(a) {
			return errors.New("elevate: an argument is empty or has a character other than printable ASCII without space")
		}
		n += len(a)
	}
	if n > DefaultMaxArgs {
		return fmt.Errorf("elevate: arguments are %d bytes, more than %d", n, DefaultMaxArgs)
	}
	return nil
}

// visiblePath refuses a resolved helper path that the platform dialog
// could show misleadingly (isHiddenArg). Start runs it on the path it
// will run, after resolving links, so the running executable is
// covered too. Spaces and non-ASCII letters stay allowed: the path
// passed the secure-location check, so only an administrator chose it.
func visiblePath(p string) error {
	if !utf8.ValidString(p) || strings.IndexFunc(p, isHiddenArg) >= 0 {
		return fmt.Errorf("elevate: helper path %q has a control, invisible or blank character", p)
	}
	return nil
}

// plainArg reports whether a is a helper argument: not empty, and only
// printable ASCII without space. pkexec shows the arguments in its
// dialog, joined by spaces; outside this set a string can look like
// another (invisible and blank characters, bidi reordering, lookalike
// letters, stacked marks, a space inside one argument). Anything else
// goes over the channel in a Call. Serve checks the same rule.
func plainArg(a string) bool {
	if a == "" {
		return false
	}
	for i := 0; i < len(a); i++ {
		if a[i] <= ' ' || a[i] > '~' {
			return false
		}
	}
	return true
}

// isHiddenArg is the rule for Options.Path, which pkexec shows in its
// dialog: only graphic characters and the plain space. Refused besides
// isHiddenText: ZWNJ, ZWJ and the soft hyphen, variation selectors,
// every space but U+0020, and the braille blank, all of which draw as
// nothing or as a blank. The path must also pass the secure-location
// check, so only an administrator can have named it.
func isHiddenArg(r rune) bool {
	switch {
	case r == ' ':
		return false
	case r == 0x200C, r == 0x200D, r == 0x00AD, r == 0x2800,
		unicode.Is(unicode.Variation_Selector, r), unicode.Is(unicode.Zs, r):
		return true
	}
	return isHiddenText(r)
}

// sanitize makes s safe to print (SR0 M6): invalid UTF-8 replaced, C0,
// DEL, C1 and so ESC removed (tab and newline become a space), at most
// max bytes.
func sanitize(s string, max int) string {
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(s, "\uFFFD") {
		if r == '\t' || r == '\n' || r == '\r' {
			r = ' '
		}
		if isControl(r) {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > max {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}
