# internal/apicompat: design notes

The package doc (doc.go, `go doc ./radlib/internal/apicompat`) is the manual:
usage, flags, exit codes, allowlist format, experimental rule and known
gaps. This file records the choices behind it (2026-12-09).

- Stdlib only (go/parser, go/types, go/build; git and go via os/exec), per
  the spec: no go/packages, no x/exp/apidiff. Packages are type-checked
  from source with function bodies skipped; the standard library comes
  from GOROOT/src through the same loader, so no export data is needed.
- One loader per platform (CGO_ENABLED=0, ToolTags from `go list` for the
  target), run in parallel; packages are cached by directory so the old
  and new trees share the standard library and identical dependencies.
- Types are compared through a canonical string (typeKey) because the two
  trees have distinct *types.Package objects. Named types are compared by
  import path and name; each exported named type of a checked package is
  diffed once at its own entry, so a change is reported once.
- Constraints are compared by type set (methods, terms, comparable via
  (*types.Interface).IsComparable). Generic struct comparability assumes
  comparable type arguments (comparableT).
- Allowlist: the format of api-breaks.txt on main
  (`PKG: IDENT: CHANGE — VERSION — REASON`). Matching is by package and
  identifier, not kind, so the prose CHANGE needs no fixed vocabulary for
  matching. API lines versus behaviour-only lines are told apart by the
  CHANGE wording (apiChangeRE in allow.go) because the real file has no
  marker. Misclassification is not safe both ways: a behaviour-worded
  line that describes an API change fails closed (it allows nothing and
  the report names it), but an API-worded line that describes behaviour
  allows any break of its identifiers. Matching also ignores the break
  kind, so a "takes ..." line allows a removal. Both are listed under
  Known gaps in doc.go; matching the kind to the wording is deferred
  until after v0.5.0 (Library Manager review, 2026-12-09).
- Experimental status comes from the old tree only (the released promise).
- Marks on names (2026-12-25, for 1.0): status is read from doc comments by
  position of the declaring identifier (types.Object.Pos), so promoted and
  instantiated members resolve to their own declaration. The mark pattern is
  looser than the "line starts with" rule of new marks because released
  tags, which are the old tree, cannot be edited. For the same reason a mark
  heading a run of lines covers the run: released names are written that way
  (radui/window's cursor constants and DragEndEvent.ScreenKnown,
  widget.PointerEvent.Momentum, and groups in cad/dwg, the LSP server and
  MPRIS), and explicit marks added later would read as demotions. Demotion
  is a failing break, so a run that swallows a released neighbour in a new
  tree is caught; a new neighbour is printed as a note.
- A type's mark is applied where the member is listed under that type, never
  by the position of the member's declaration: aliases and embedding share
  declarations, and a mark on an unexported type would take promised names
  with it.
- New names fail until listed, in a file (api-new.txt) rather than a flag or
  a comment in the source: adding to the promise shows up in a diff, and the
  file is merged by union, so branches that both add lines do not collide.
- Tests: testdata/breaks has a module pair with one package per break kind
  and compatible addition plus an allowlist; testdata/dep checks a
  constraint from a required module (the radui-go case); TestRun builds a
  git repository from the fixture and checks exit codes. No network.
- Major version module paths (2026-12-13): the root module's trailing /vN
  (N >= 2) is stripped from the path each package is type-checked under
  (canonIn, through tree.typePath), so every downstream comparison (package keys, typeKey,
  allowlist matching, reports) sees one path for a package in v1 and v2.
  Allowlist PACKAGE is module-relative, so v2 lines are written exactly
  like v1 lines (`web/sri: Foo: removed ...`), never with the module path
  or /v2. testdata/major is the module pair.
- Required modules too (2026-12-14, radui #119): radui-go/v2 requires
  radlib-go/v2, and its signatures are full of radlib types; with only the
  root module stripped every one of them changed path (626 false breaks).
  Each package of a required module is also type-checked under its path
  without that module's /vN (canonIn). Cost: a tree requiring both m and
  m/v2 would see one path for both; no tree here does.
  testdata/depmajor is the module pair.
- radgo (2026-12-20): radlib-go and radui-go became one module,
  git.radon.win/radon/radgo, with the old trees in radlib/ and radui/ and
  versions restarting at v0.2.1. The last releases exist only as
  legacy/radlib-go/v2.0.0 and legacy/radui-go/v2.0.0. -oldsub dir=ref
  assembles the old tree from those refs into folders of one temporary
  module with the new module path (the folders' go.mod files are removed,
  so packageDirs does not skip them as nested modules) and maps each old
  module path to <module>/dir (tree.pathMap, applied before the
  major-version rule in tree.typePath). Imports between the old modules
  resolve to the folders through tree.subs. -oldpath adds or overrides a
  mapping. The default -old is the highest vX.Y.Z tag reachable from HEAD
  (semver order), so legacy/... tags are never picked. One allowlist at
  the module root, PACKAGE relative to it (radlib/..., radui/...).
  testdata/oldsub is the fixture (TestOldSub builds the git repository).
