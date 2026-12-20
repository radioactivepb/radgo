> Built on feat/17-primary-shortcut (issue #17). This file is the design record; where the code
> differs, the code and its godoc win. Decisions made at build time:
> - Open question 1: Super reads "Super" on Linux, "Win" on Windows.
> - Open question 2: a label that doesn't parse is shown as written, with no log.
> - Open question 3: order Ctrl+Alt+Shift+Super on Linux and Windows.
> - A bare "+" (the Plus key, no modifiers) stays valid, as before, so that every Shortcut String
>   writes parses back; "Ctrl+Ctrl+S" and other repeated modifier names are errors.
> - No per-menu parse cache: MenuBar.Shortcut parses each label per key press, as it did before;
>   add a cache if profiles show it.
> - KeyPageUp/PageDown and the Lock and Print Screen keys are written with a space ("Page Down").

# Sketch: one `Primary+` shortcut token, resolved in `window`

Status: design sketch for review (task 22). No code yet.
Decision behind it: DECISIONS.md, 2026-12-08: "shortcuts use a single
`Primary+` token resolved once in `window`, no separate `Mod+`; the Mac
exceptions such as Control+Tab stay explicit."

## Problem today

The "Command on a Mac, Control elsewhere" rule is written out in four
places, and they don't fully agree:

| Where | What it does |
|---|---|
| `widget.ModCommand` (modcmd_darwin.go / modcmd_other.go) | constant: ModSuper on darwin, ModCtrl elsewhere |
| `widget.PlatformShortcut(s)` | string rewrite "Ctrl+" to "⌘" on darwin, except Tab and Page keys |
| `widget/editor.go` `shortcutLabel` | builds "⌘Z" or "Ctrl+Z" for the context menu |
| `apps/notes/helpers.go` `platformKeys` | its own string rewrite with `ReplaceAll`, a slightly different exception list |

The menu shows `MenuItem.Shortcut` exactly as written, and the
accessibility description (widget/access.go) reads it out as written.
So an app has to pre-rewrite every label per platform, or a Mac user
sees and binds "Ctrl+S". The parser lives in `widget` (shortcut.go), so
an app that binds keys without a menu has no public way to parse a
shortcut at all.

## Proposal

### Package window (new, add-only)

```go
// ModPrimary is the platform's main shortcut modifier: Command (ModSuper)
// on macOS, Control (ModCtrl) on Linux and Windows. "Primary" in a
// shortcut string means this modifier.
const ModPrimary Mods = ModSuper // keys_primary_darwin.go
const ModPrimary Mods = ModCtrl  // keys_primary_other.go (!darwin)

// Shortcut is a key with the exact modifiers that must be held.
type Shortcut struct {
	Mods Mods
	Key  Key
	// Plus is true when the key was written as "+" or "Plus". It then
	// also matches Shift+Equal and the keypad plus (see Match).
	Plus bool
}

// ParseShortcut reads a shortcut such as "Primary+S",
// "Primary+Shift+Z", "Ctrl+Tab", "Alt+F4", "F5", "⌘S" or "⇧⌘S".
//
// Modifier names, any case: Primary (ModPrimary), Ctrl / Control / ⌃,
// Shift / ⇧, Alt / Option / Opt / ⌥, Super / Cmd / Command / Win /
// Meta / ⌘. Ctrl always means the Control key, also on macOS; write
// Primary for "Command on a Mac, Control elsewhere". Key names are
// those of ParseKey. It returns ErrBadShortcut (wrapped, with the
// input) for anything it can't read.
func ParseShortcut(s string) (Shortcut, error)

// MustParseShortcut is ParseShortcut that panics; for package-level
// tables of fixed shortcuts.
func MustParseShortcut(s string) Shortcut

// Match reports whether e is a press of sc with exactly sc's
// modifiers, ignoring Caps Lock and Num Lock. A Plus shortcut also
// matches Shift+Equal and KeyKPAdd. Releases never match.
func (sc Shortcut) Match(e KeyEvent) bool

// String formats sc for this platform's menus and help text:
// "⇧⌘S" on macOS (Apple's ⌃⌥⇧⌘ order, no separators),
// "Ctrl+Shift+S" on Linux and Windows (order Ctrl, Alt, Shift, Super;
// Super reads "Win" on Windows). The zero Shortcut formats as "".
// ParseShortcut(sc.String()) gives sc back on the same platform.
func (sc Shortcut) String() string

var ErrBadShortcut = errors.New("window: bad shortcut")
```

`ParseShortcut` is the code that is in `widget/shortcut.go` today
(`parseShortcutPlus`), moved and given the `Primary` name. `Match` is
today's `matchShortcut`. Nothing in window changes behaviour.

### Package widget

- `MenuItem.Shortcut` keeps its type (string). Its doc says: write
  "Primary+S" for the platform's usual shortcut; "Ctrl+" means Control
  on every platform.
- The menu draws `sc.String()` instead of the raw label when the label
  parses, and the raw label when it doesn't (so free text still shows).
  The accessibility description uses the same formatted text, so
  VoiceOver says "Command S", not "Primary plus S".
- `MenuBar.Shortcut(e)` binds through `window.ParseShortcut` /
  `Shortcut.Match`. Parsed shortcuts are cached per item label inside
  the menu bar, so key presses don't re-parse every label.
- The editor's context menu uses "Primary+Z" etc. (`shortcutLabel`
  goes away).
- `ModCommand` stays as `= window.ModPrimary`, marked
  `// Deprecated: use window.ModPrimary.`
- `PlatformShortcut(s)` stays, behaviour unchanged, marked
  `// Deprecated: write "Primary+" in MenuItem.Shortcut instead.`

### apps/notes

`platformKeys` is deleted. Menu labels become "Primary+N", "Primary+S"
and so on. Tab cycling stays written as "Ctrl+Tab" /
"Ctrl+Shift+Tab" / "Ctrl+Page Down": these are the explicit Mac
exceptions, and they now need no special code because "Ctrl" means
Control everywhere. The shortcuts help text is built from parsed
shortcuts with `String()` rather than from a Markdown string run
through a rewrite.

## The Mac exceptions

There is no automatic exception list. "Primary+Tab" means Command+Tab
on a Mac (which the system takes for app switching), and that is what
the app asked for. Apps write "Ctrl+Tab" when they mean Control on
every platform. `PlatformShortcut` keeps its Tab and Page exceptions
only because it is deprecated and must not change behaviour.

The `ModPrimary` doc lists the common ones so app authors don't have
to look them up: tab switching (Ctrl+Tab, Ctrl+Page Up/Down), and
Ctrl+Space being the input source switch on macOS.

## Planned package docs (doc gate)

- window package doc, new section "Keyboard shortcuts": a five-line
  example parsing "Primary+S", matching it in an event loop, and
  printing it for a menu.
- Godoc on every new name above (written in the sketch already).
- Runnable examples: `ExampleParseShortcut` (prints String() for
  "Primary+Shift+Z"; output pinned for !darwin with a build-tagged
  darwin twin), `ExampleShortcut_Match`.
- widget `MenuItem.Shortcut` doc rewritten as above; widget package doc
  menu example switched to "Primary+".

## Migration

| Today | After | Breaks? |
|---|---|---|
| `widget.PlatformShortcut("Ctrl+S")` | `"Primary+S"` | no, old call deprecated, still works |
| `widget.ModCommand` | `window.ModPrimary` | no, alias deprecated |
| app's own `platformKeys` rewrite | `"Primary+"` labels | no, but see below |
| Menu label "Ctrl+S" on macOS | still binds Control-S; now **shown** as "⌃S" | display only |
| Menu label "⌘S" on Linux | still binds Super-S; now shown as "Super+S" | display only |

No exported signature changes, so nothing goes in api-breaks.txt. The
one visible change is that the menu shows the platform form of a label
instead of the raw text; it only differs from today where the raw text
already disagreed with what it bound. Noted in the changelog.

## Failure cases and tests

- Table test over every spelling: names, glyphs, any case, "Ctrl++",
  "Ctrl+Plus", "KP+", "Ctrl+Num+", "Primary" on both platforms (via an
  internal `parseShortcutFor(s, mac bool)` so Linux CI covers the Mac
  rules).
- Round trip: `ParseShortcut(sc.String()) == sc` for every key and every
  modifier set, for both platform formatters.
- Bad input: "", "+", "Primary+", "Foo+S", "Ctrl+Ctrl+" return
  ErrBadShortcut; a fuzz test that ParseShortcut never panics and that
  any accepted input round-trips.
- Match: exact mods only, Caps/Num Lock ignored, releases ignored, the
  Plus extension.
- widget: menu shows "⌘S" for "Primary+S" with `macKeys` forced, a11y
  description uses the formatted text, deprecated helpers unchanged
  (existing tests stay).

## Rejected alternatives

- **`Mod+` as a synonym.** DECISIONS.md settles one name. Two names for
  one thing means two spellings in every app and every search.
- **Automatic Mac exceptions inside `Primary`** (Primary+Tab meaning
  Control+Tab on a Mac). Hidden rules surprise people; an explicit
  "Ctrl+Tab" says what it does on every platform.
- **Resolve "Primary" in widget only.** Apps that bind keys without a
  menu (RadPad, game-style loops using `Root.Step`) would have to
  reimplement it; the decision says window.
- **Change `MenuItem.Shortcut` to a `window.Shortcut` value.** Clearer
  types, but breaks every app's menu tables for little gain; the string
  plus a parse cache gives the same result without a break.
- **Keep showing the raw label.** Then "Primary+S" would appear
  literally in menus, or apps would still need a rewrite step.
- **Panicking ParseShortcut / bool result.** An error with the input
  says what was wrong; MustParseShortcut covers fixed tables.

## Open questions for review

1. Super's label on Linux: "Super" (GNOME, KDE settings) or "Meta"
   (KDE shortcuts dialog)? Sketch says "Super".
2. Should a menu label that fails to parse log once in debug builds?
   Sketch says no (free text is allowed).
3. Order of Alt and Shift on Linux/Windows: Ctrl+Alt+Shift (Windows) vs
   Ctrl+Shift+Alt (GNOME)? Sketch picks Ctrl+Alt+Shift.

## Overlap

Checked 2026-12-09 against the other team's branches: none adds a
Primary token. ui/hidpi-keys (WIP, paused) changes widget/menu.go and
widget/root.go key handling; the implementation of this sketch touches
menu.go and shortcut.go, so it should start after hidpi-keys lands or
rebase on it.
