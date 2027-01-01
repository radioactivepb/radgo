# API style guide

RadLib (`radlib/`) and RadUI (`radui/`) follow this guide. It is the one
style guide and stability policy for the radgo module; until Dec 20,
2026 radlib-go and radui-go each carried a copy. It describes what the best packages here already do, so
new code matches them and older code can be brought in line. When a rule
and a good reason disagree, follow the reason and say why in the doc
comment.

The aims, in order: an API that is hard to misuse and never breaks
callers; easy defaults that still leave room for creativity (compose,
restyle, extend, escape hatches); and the Go standard library's
conventions everywhere. **If the standard library has it, use it**, and
extend it through its own interfaces rather than beside them.

**Version names.** radgo's releases are tagged `vX.Y.Z`, by semantic
versioning. "The compatibility promise" below covers radgo from 1.0.0
on. "The next breaking release" is 2.0.0, which has the import path
`git.radon.win/radon/radgo/v2`. An older number in a past-tense
statement names a release before 1.0: one of radgo's 0.x, or one of
RadLib or RadUI from before they became radgo
([MIGRATING.md](MIGRATING.md)).

## Packages and names

- Packages live under a domain folder (`compress/zstd`, `net/quic`,
  `doc/pdf`, `widget/syntax`), never at the top level. Names are short,
  lower case, singular, and say what the package is (`pdf`, `spell`,
  `syntax`), not `util` or `common`.
- No stutter: `pdf.Writer`, `spell.Dictionary`, `syntax.New`, not
  `pdf.PDFWriter` or `spell.NewSpellDictionary`.
- Getters have no `Get`: `Text()` and `SetText(s)`; booleans read as
  questions (`Enabled()`, `Has(id)`, `IsBlock()`). Protocol bindings may
  mirror the protocol's own request names (`Seat.GetPointer` for
  `wl_seat.get_pointer`).
- Initialisms keep one case: `URL`, `ID`, `HTTP`, `JSON`, `newURLParser`.
- Units are in the name or the doc comment, never left to guess:
  `AutosaveMillis`, `time.Duration` for times, "in logical pixels",
  "byte offset", "UTF-8 bytes, not runes".
- Constants and sentinel errors are grouped and documented as a set.

## Constructors and options

- `New(required, args, opt *Options)`: the required inputs as
  parameters, everything optional in an `Options` struct, **nil meaning
  all defaults** (`cookiejar.New(nil)`, `fts.New(nil)`,
  `pdf.NewWriter(w, nil)`, `pdfexport.Write(w, view, nil)`).
  The intl constructors are an exception on purpose: `datetime`,
  `displaynames`, `duration`, `list`, `message`, `number` and `reltime`
  take `New(tag string, o Options)` and `collate` takes
  `New(tags []string, o Options)`, with `Options` by value and
  `Options{}` meaning all defaults. They are consistent with each other
  and frozen that way at v1 (archive/DECISIONS-radlib-pre-0.2.md, the
  intl/message `New` line);
  do not "fix" them to `*Options`.
- Each option field's doc says what its zero value means: "Zero means
  512 MB", "Empty means the system language". Zero always means the
  default; if zero must also be a real choice, add a separate flag
  (`Tokens.Square` beside `Tokens.Radius`) rather than a sentinel such
  as -1.
- Defaults that callers may want to name are exported constants
  (`DefaultMaxLineLength`, `apng.DefaultMaxPixels`).
- A constructor copies the options it is given; changing the struct
  afterwards does not change the object. Settings that may change later
  are exported fields or setters on the object itself
  (`Highlighter.MaxLineLength`, `Checker.Color`, `Root.FollowSystem`).
- Functional options (`opts ...Option`) are not used; one options struct
  is easier to read, document and extend. The exception is mirroring a
  well-known API (`oauth2.AuthCodeOption`).
- radui layout helpers may return their receiver for chaining
  (`Column(...).WithGap(0).WithPadding(Pad(16))`), and generic helpers
  may return their argument (`Grow(w, 1)`, `WithSize(w, 0, 200)`).
- Callbacks are exported `On…` function fields (`OnChange`, `OnClose`),
  nil meaning none, called on the goroutine documented for the type.
- `Must…` variants exist only for inputs that are usually literals
  (`regex.MustCompile`, `message.MustParse`), and panic with the error.

## Zero values

- Make the zero value useful when that is cheap: `Tokens{}` is the
  built-in look, `Options{}` is the defaults, a zero `Span` is plain
  text.
- When it cannot be (internal maps, a parsed grammar), say "use New" in
  the type's doc. Methods on a nil pointer are not part of the API
  unless documented.

## Errors

- Messages start with the package name and a colon, are lower case and
  have no final punctuation: `errors.New("pdf: decoded stream too
  large")`. Wrapped errors add context the same way:
  `fmt.Errorf("zip: %s: %w", name, err)`.
- **Sentinels** (`var ErrNotFound = errors.New("spell: ...")`) are for
  conditions callers branch on: not found, too large, unsupported,
  closed. Derived conditions wrap the general one so both match:
  `ErrDecodeBudget` wraps `ErrTooLarge`.
- **Typed errors** (`*SyntaxError{Line, Col, Msg}`,
  `*KeyMismatchError{Host}`) are for failures whose details callers
  use. Return them as pointers; implement `Unwrap` when they carry a
  cause.
- Always wrap with `%w` so `errors.Is` and `errors.As` work; document
  which sentinels and types a function can return.
- Bad input never panics, hangs or exhausts memory: it returns an error.
  Panics are for programmer errors that the doc comment names (an
  out-of-range index, a nil required argument) and for `Must…`.
- A function returns a usable value with a non-nil error only when the
  doc says so (partial reads, `io.Reader` style).

## Context

- Anything that waits on the network, another process or a long
  computation takes `ctx context.Context` as its first parameter and
  returns promptly with an error wrapping `ctx.Err()` when it is
  cancelled (`stun.Client.Do(ctx, ...)`, `doh.Resolve(ctx, name)`).
- Contexts are never stored in structs. Types with a lifetime (a
  connection, a watcher) have `Close`.
- Pure in-memory parsing and encoding takes no context; it is bounded by
  limits instead.
- `net/sftp` and parts of `net/ssh` have `Name` and `NameContext` pairs
  from before this rule. New API does not add such pairs.

## Limits and budgets

Everything that reads untrusted input is bounded by default, so a small
hostile file cannot take unbounded memory, time or stack.

- Bound decoded size, pixel counts, element counts, nesting depth and
  total work (a decode budget across a whole document, not only per
  item: `pdf.Options.MaxDecodeTotal`).
- Defaults are safe for untrusted input and generous for real files,
  exported as `DefaultMax…` constants, overridable with an option field
  where zero means the default (`MaxPixels`, `MaxStreamSize`).
- In a limit option, zero is the default and a negative value is no
  limit, except where a package's docs say that a limit cannot be turned
  off or cap it. `encoding/jsonc` and `encoding/msgpack` are such
  packages: they decode untrusted data, so no setting removes a limit, a
  negative value means the default and a program that needs more sets a
  large number. In `encoding/cbor`, `text/diff`, `text/glob`,
  `net/jsonrpc` and `text/semver` a negative value lifts the limit (some
  only to a high cap).
- Going over a limit returns an error wrapping the package's
  `ErrTooLarge` (or a typed error naming the limit), never a panic.
- Algorithms on untrusted input must not be quadratic (or worse) in the
  input size; where a format makes that unavoidable, the work budget
  covers it. Recursive descent has a depth limit.
- Tightening a default limit for safety is not a breaking change; note
  it in the README and the changelog.
- A streaming decoder that keeps history bounds it too, whatever the
  stream declares: `zstd.ReaderOptions.MaxWindow`, and
  `lzma.ReaderOptions.MaxDictSize` and `xz.ReaderOptions.MaxDictSize`
  (all 128 MiB by default; zero means the default). A stream that needs
  more is refused from its header, before the history is allocated, with
  `zstd.ErrWindowTooLarge`, `lzma.ErrDictTooLarge` or
  `xz.ErrDictTooLarge`. For lzma and xz a negative value removes the
  limit; zstd's can only be lowered.

## I/O

- Accept the smallest standard interface that works: `io.Reader`,
  `io.Writer`, `io.ReaderAt` with a size for random access, `fs.FS` for
  trees of files. Offer `[]byte` forms for small inputs
  (`Parse(b []byte)`) and path conveniences (`Open(path)`,
  `OpenFile(name, opt)`) on top, not instead.
- Stream where the format allows; do not read a whole input into memory
  unless the format needs it, and say so when it does.
- Types holding resources implement `io.Closer`. Writers that buffer
  have `Flush` or document that `Close` flushes.
- Implement the standard library's interfaces instead of parallel ones:
  `image.Decode` registration, `http.RoundTripper`, `http.CookieJar`,
  `hash.Hash`, `io.WriterTo`, `encoding.TextMarshaler`, `fs.FS`,
  `sort.Interface` where natural.
- Say whether a function keeps (aliases) slices it is given or returns
  slices that alias internal state (`dnsmsg.Parse` aliases its input;
  copy before caching).

## Concurrency

- Every exported type's doc says how it may be used: "safe for
  concurrent use", or "use from one goroutine" (radui: "from the UI
  goroutine"; `Root.Post` hands work to it).
- No mutable package-level state, no global registries that callers must
  set up, no `init` side effects beyond registering with the standard
  library (image formats). Exported package-level values (`LightPalette`,
  `FlatpakPermissions`) are defaults to copy, documented as not to be
  modified.
- A package that starts goroutines documents them and stops them with
  `Close` or the context; nothing outlives its owner silently.

## Extensibility (radui and pluggable radlib APIs)

- Prefer small interfaces at the point of use over large concrete
  types, so callers can supply their own: `widget.Widget`,
  `TextStyler`, `gfx.Canvas`, `text.GlyphDrawer`.
- Optional capabilities are optional interfaces checked with a type
  assertion (`ThemeChanger`, `Attacher`, `HoverPainter`,
  `TextResetter`), so adding one never breaks existing implementations.
- Built-in implementations use only exported API: a custom widget or
  styler can do everything a built-in one does. Hooks that replace or
  adjust a default (`DocView.Build`, `Highlighter.Style`,
  `Checker.Ignore`) take the default's inputs and may fall back to it.
- Look comes from the theme (`Theme`, `Tokens`, `Theme.Type`), never
  from constants inside widgets, so restyling reaches everything.
  Themes are values: copy, change, and set; never modify one in use.

## Documentation

This section is a merge gate: reviewers reject a branch whose public API is undocumented or whose use needs knowledge from outside its own docs. See [the documentation gate](.agent/DOCUMENTATION-GATE.md) for the full rule and the audit order.

- Every package has a package comment: what it is for, what it
  implements (with spec or reference versions), its main types, and a
  short code sample.
- Every exported identifier has a doc comment starting with its name
  that says what it is, its units, what zero or nil means, the errors it
  returns, whether it retains its arguments, and its concurrency rule
  if that differs from the type's.
- Each package has runnable `Example` functions for its main uses, with
  `// Output:` where the output is deterministic (print strings with
  thin or no-break spaces with `%q`).
- The package catalogues (radlib/README.md, radui/README.md) list every
  package with its status and keep usage sections current; `.agent/` records decisions and known
  gaps.
- Test data records where it came from and its licence.

## Testing

- Test against a reference implementation where one exists (the C
  library, a browser, the spec's test suite) and record how to
  regenerate the expected data.
- Fuzz every parser and decoder of untrusted input.
- Default `go test ./...` is hermetic: no network, no services, no
  installed tools required. Interop tests are gated by environment
  variables and skip otherwise.
- Check `GOOS=darwin`, `GOOS=windows`, linux/arm64 and `GOARCH=386` builds before
  pushing; never use cgo.

## Stability and experimental packages

A gap in an API is acceptable; incorrect behaviour is not.

- A package is **stable** when its behaviour has been checked against a
  reference (a specification's test suite, another implementation, or
  recorded vectors) and it has had a review pass. The README's testing
  table says what it was checked against.
- Every public library package states its status in its package doc
  (radlib #97), under a `# Status` heading, as one of

      # Status

      Stable: inside the compatibility promise (API.md, "Stability and
      experimental packages").

  or the `Experimental:` section below. A line starting `Stable:` or
  `Experimental:` is the status line; a package has exactly one kind.
  `TestPackageStatus` in internal/apicompat fails for a package without
  one. Internal packages and commands are exempt.
- One part of a stable package can be experimental by itself: the doc
  comment of the name (func, type, method, field, interface method, const
  or var) has a paragraph that starts `// Experimental: <why, or since
  when>`. On a type it covers the type's fields, methods and constants; on a
  const or var group, or on the first line of a block of lines, it covers
  them all (the rules are in internal/apicompat/doc.go, "Marked names").
  Such a name is outside the promise until the mark is removed. Never add a
  mark to a name that was released without one: that takes back a promise,
  and apicompat fails it (demoted).
- A new name in a stable package is either marked so, or promised from the
  release that ships it and listed in the root `api-new.txt`; apicompat
  fails a new name that is neither.
- A package that is incomplete, or whose behaviour has not been checked
  that way, is **experimental**. Its package doc carries a section

      # Status

      Experimental: <what is missing or unverified>.

  and its README row says "experimental". Experimental packages may
  change or be removed without the deprecation steps below. A stable
  package may use one inside (radui/text draws colour emoji with
  image/gfx/colorglyph, radui/widget reads font settings with
  font/fontconfig), but an experimental type shows only in exported API
  that is itself marked experimental (such as widget's
  DocumentOptions.Recent), and a change to the experimental package must keep what the
  stable one documents working.
- No experimental package is inside the compatibility promise (Josh,
  2026-12-11, radlib #33). The rule, as the README states it:
  "Experimental: may change in any release; packages graduate one at a
  time in a minor release." A package graduates by dropping its
  `Experimental:` line in a minor release, after it meets the stable
  bar above; the release notes name it. Every other public package is
  stable: from 1.0.0 it changes only in compatible ways until the next
  breaking release. Commands (`radui/apps/notes`, `radui/examples/`) and
  `internal/` are not API.
- A design with no working implementation (its exported functions only
  panic "unimplemented" or only return an unsupported error) is not a
  public package. It lives under `internal/sketch/<path>`, where `<path>`
  is the import path it will take, with its DESIGN.md, and moves to
  `<path>` when enough of it works to be useful. A package with some
  working functions stays public and experimental.
- What a package does not support is listed in its doc. Unsupported
  input returns an error or is documented as skipped; it is never
  silently handled wrongly.

## The API index

[llms.txt](llms.txt) and [docs/api](docs/api/packages.md) are generated from
the source and its doc comments. After a change to an exported name, a
signature or a package's first sentence, run `go run ./internal/apiindex`
and commit what it writes; CI fails while it is out of date. Never edit the
files by hand. After a merge conflict in them, run it again.

## Compatibility and deprecation

The supported public API is every package of radlib/ and radui/ outside
`internal/` that is not a command, less what is marked Experimental.
`go run ./radlib/internal/apicompat -only-breaks` compares it with the last
release and fails on a removed name, a changed signature or type, a method
added to an interface that others implement and the like. It sees
declarations only, not behaviour; [its doc](radlib/internal/apicompat/doc.go)
lists what it misses ("Known gaps"). A break it finds passes only with a line
in [api-breaks.txt](api-breaks.txt). Adding such a line needs the owner's
explicit approval in the issue or pull request that adds it; a reviewer
rejects one without it.

Under the compatibility promise (from 1.0.0), callers' code must keep
compiling and behaving the same for every stable package until the next
breaking release:

- Add rather than change. A new field, method, function or optional
  interface is fine; a changed signature, a removed identifier or a new
  meaning for an old one is not.
- To replace an API, add the new one and mark the old one with a
  paragraph `// Deprecated: use X instead.` in its doc comment. It
  keeps working until the next breaking release at least; the release notes mention the move.
- Bug fixes may change behaviour that was wrong; note visible ones in
  the release notes. Defaults that look different (a colour, a size) change only
  when the change is the point, and are noted.
- Zero values and nil options keep their meaning forever.
- The values of `Default…` and `Max…` constants may change; such a
  change then takes a line in api-breaks.txt.

### What the promise leaves out

The promise covers the Go API of the stable packages: its names, its types,
and what their documentation says they do. The things below are not part of
it and can change in any 1.x release. The changelog names the changes that
can be noticed.

In Go code:

- Struct literals without field names, conversions between struct types,
  and `==` or map keys on option and result structs, unless the type's
  documentation says that its values can be compared. Any struct can get
  new fields.
- Dot imports, and types that embed a type of radgo and have a name of
  their own that a later field or method of that type also has.
- Names marked Experimental, `internal/` packages, commands and examples.
- The Go version. A minor release can need a newer one
  ([SUPPORT.md](SUPPORT.md)).

In what the code does:

- The text of errors, and of `String` methods where the documentation
  doesn't give it. Test errors with `errors.Is` and `errors.As`; an error
  can come to match more than it did.
- How things look: colours, sizes, exact pixels, and the wording of
  built-in texts. This includes how `image/svg` and the other renderers
  draw, and which graphics card or driver is used.
- Limits that are lowered for safety, and input that is refused because it
  is hostile or was never valid.
- Terminal emulation (`text/vt`): what each escape sequence does, how it is
  answered, and how the shell's prompt, input and output are recognised.
  Coming closer to xterm or kitty is a fix.
- The bytes that `Encode` and `EncodeMouse` of `text/vt/keys` produce. They
  follow xterm and kitty, and correcting them is a fix.
- Environment variables and values that the documentation calls outside the
  promise, such as `RADUI_GPU=d3d12`.

In files:

- What a stable package wrote for itself to read again, such as a
  `storage/kv` database, every later 1.x can read. An earlier version may
  refuse a file that a later one wrote, or a part of it, with an error,
  unless the package's documentation says otherwise.
- How such a file is laid out inside is part of the API only where the
  package documents it. Caches and unfinished work, such as the `.part`
  file of a download, may be started afresh.
