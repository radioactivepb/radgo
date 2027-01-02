package vt

// Options configure a Screen. A nil *Options, or a zero field, means the
// default. NewScreen copies what it needs; changing the struct afterwards
// does not change the screen. Settings that may change while the screen
// runs have setters on Screen instead (SetScrollback, SetFileMedia,
// SetColors, SetClipboardHandler and the others).
type Options struct {
	// OnReply is called, inside Write or another call of the Screen (see
	// the package documentation), with bytes the terminal must send back to
	// the program: answers to status, size, colour and capability queries,
	// kitty graphics and clipboard replies. The front end writes them to
	// the pty. The slice is not used again by the screen, so it may be
	// kept. Nil drops every reply, which suits a screen that only renders
	// output.
	OnReply func(reply []byte)

	// OnResume lets Write leave a picture that takes long to decode, a PNG
	// of 4K for example, to another goroutine, so that the front end can take
	// keys and draw meanwhile. Write then returns, and the screen keeps what
	// is written to it until the front end calls Screen.Resume. OnResume is
	// called on the other goroutine when it is time for that: have the
	// goroutine that owns the Screen call Resume then. It can come before the
	// Write that found the picture has returned, and once more after the
	// Screen is no longer used. It must not call the Screen itself.
	//
	// Nil, the default, has Write decode every picture before it returns.
	//
	// Experimental: new in 0.7.
	OnResume func()

	// Scrollback is how many lines of history the primary screen keeps.
	// Zero means none; SetScrollback changes it later.
	Scrollback int

	// MaxImageBytes bounds the decoded pixels, frames included, of all
	// images the screen keeps, in bytes. Past it the oldest images are
	// dropped. It is the limit for one image too, at 4 bytes a pixel and
	// at most 10000 pixels a side (7680x4320 needs 127 MiB). A larger one
	// is refused before it is decoded. Up to this limit a small
	// compressed file can ask for all of it, and decoding can take four
	// times the image's size for a moment. A PNG sent in the output
	// itself may take 64 MiB, and sixel text 85 MiB, however large the
	// budget is; a program can send a larger PNG as a file (t=f, see
	// FileMedia), without zlib around it. Zero or negative means
	// DefaultMaxImageBytes (there is no "no limit" setting, unlike the
	// MaxSize fields of other packages).
	MaxImageBytes int

	// FileMedia lets programs have images read from files and shared
	// memory (kitty graphics t=f, t=t, t=s), as kitty does. False, the
	// default, refuses them: a program on another machine (over ssh) could
	// otherwise make the terminal read this machine's files. Only regular
	// files outside /proc, /sys and /dev are ever read, without following
	// a symlink after it was checked. As the protocol asks, a shared
	// memory object is removed once its image is decoded, but only if it
	// belongs to the user and is exactly as large as the image, or filled
	// with zeros to a whole page. Output that knows an object's name can
	// still have it removed. SetFileMedia changes it later.
	FileMedia bool

	// TextSizing says that the front end draws text of other sizes, which
	// programs send with kitty's text sizing protocol (OSC 66). Its cells
	// have a Rune that is no character: ask Screen.SizedText of each cell.
	// False, the default, shows such text at the normal size, in cells
	// like any other, and programs that ask are told that sizes are not
	// supported.
	TextSizing bool

	// LineSizes says that the front end draws lines of double width and height
	// (DECDWL and DECDHL, ESC # 3 to ESC # 6): ask Screen.LineSize of each
	// line. False, the default, ignores the sequences, so all lines are
	// normal ones.
	//
	// Experimental: new in 1.6.
	LineSizes bool

	// NoPictures says that the front end draws no pictures. Programs that
	// ask are then told so: DA1 does not name sixel, XTSMGRAPHICS is
	// refused, and commands of kitty's graphics protocol are not answered.
	// So they can show something else, such as text. Pictures that come all
	// the same are ignored, also iTerm2's, and take no room on the screen.
	// False, the default, keeps them for Screen.Images.
	//
	// Experimental: new in 1.0.
	NoPictures bool

	// Version is the answer to XTVERSION (CSI > q), conventionally a name
	// and a version such as "myterm 1.2". Empty means "vt".
	Version string

	// TermName is the terminfo name XTGETTCAP reports for TN and name.
	// Empty means "xterm-256color".
	TermName string

	// PointerShapeKnown reports whether the front end can show a pointer
	// shape (a CSS or X11 cursor name), to answer OSC 22 queries. Nil
	// means every name is unknown. It is called inside Write.
	PointerShapeKnown func(name string) bool
}
