// Command apicompat reports the exported API changes of a Go module between
// two git revisions and fails when one would break code that compiles
// against the older revision.
//
// It exists for the versioning policy of radgo (git.radon.win/radon/radgo,
// which holds radlib/ and radui/; API.md, "Compatibility and
// deprecation"): before a release, every incompatible change since the
// last tag must either be undone or be listed, with its reason, in
// api-breaks.txt at the module root; and every new name of a Stable package
// must either carry an "Experimental:" mark or be listed in api-new.txt,
// which promises it. It uses only the standard
// library (go/parser, go/types, go/build, and git and go through os/exec).
//
// # When to use it
//
// Run it before tagging a release, and on a branch that touches exported
// API, to see what changed since the last tag. Do not use it as proof that
// a release is compatible: it sees declarations, not behaviour (a changed
// zero value or error is invisible to it), and it has the gaps listed
// below. It is not a general-purpose tool for other people's modules; it
// is tuned to how radgo (and before it radlib-go and radui-go) is laid out.
//
// # Usage
//
// Normal use, from the radgo repository root (this is what CI runs; the
// old ref is the highest vX.Y.Z tag reachable from HEAD, v0.2.1 or later):
//
//	go run ./radlib/internal/apicompat -only-breaks
//	go run ./radlib/internal/apicompat -old v0.2.1 -new origin/main
//
// Against the last releases before the merge (radlib-go and radui-go
// v2.0.0, which is radgo 0.2.0), until v0.2.1 is tagged:
//
//	go run ./radlib/internal/apicompat -only-breaks \
//	    -oldsub radlib=legacy/radlib-go/v2.0.0 \
//	    -oldsub radui=legacy/radui-go/v2.0.0
//
// The old tree is extracted with git archive into a temporary directory;
// the new tree is the working tree of -dir unless -new names a ref.
//
// With -oldsub the old tree is assembled instead: each dir=ref puts ref's
// whole tree (a module with its go.mod at the top of the ref) into folder
// dir of a temporary module whose path is the new tree's module path.
// Each folder's own module path is then mapped to <module>/dir, for its
// packages and for imports of them: git.radon.win/radon/radlib-go/v2/web/sri
// is compared as git.radon.win/radon/radgo/radlib/web/sri, so the module
// move is not reported, and a radlib type in a radui signature is the same
// type on both sides. -oldpath old=new adds a mapping of its own (also
// with a plain -old tree, for a module that only changed its path) and
// replaces the one -oldsub implies for the same old path. The assembled
// module requires what the folders' modules required, minus those
// modules themselves.
//
// For a tree that requires another module (radui-go required radlib-go),
// the version each tree's go.mod requires is taken, in
// order, from a replace directive, the module cache (GOMODCACHE), the git
// repository containing the current directory or a -modsrc repository (the
// tag, or a pseudo-version's commit, is extracted with git archive), and
// last from go mod download, which needs the network. So running it from
// a clone that has the required commits works offline. radgo itself
// requires nothing.
//
// Every package is type-checked once per platform with CGO_ENABLED=0 for
// linux/amd64, linux/arm64, linux/386, darwin/arm64 and windows/amd64, and
// a change found on only some of them is reported with "[only ...]". Packages under
// internal/, testdata/, vendor/, directories starting with "." or "_",
// nested modules and commands (package main) are not part of the API.
//
// # Flags
//
//	-dir dir        module root to check (default "."; -C is the same)
//	-old ref        old git ref (default: the highest tag named vX.Y.Z,
//	                semver order, reachable from HEAD; tags with other
//	                names, such as legacy/radlib-go/v2.0.0, are ignored)
//	-oldsub dir=ref build the old tree from ref's whole tree in folder dir
//	                (below the module root), its module path mapped to
//	                <module>/dir; repeatable; not with -old
//	-oldpath o=n    compare old-tree import path o, and paths below it, as
//	                n; repeatable
//	-new ref        new git ref (default: the working tree)
//	-platforms l    comma-separated GOOS/GOARCH list (default as above)
//	-allow file     allowlist (default <dir>/api-breaks.txt; a missing default
//	                file is an empty allowlist, a missing -allow file an error)
//	-accept file    accepted new names (default <dir>/api-new.txt, with the
//	                same rule for a missing file)
//	-only-breaks    leave compatible additions and accepted new names out of
//	                the report
//	-json           write the report as JSON
//	-v              log where trees and required modules come from
//	-modsrc m=dir   take required module m from the git repository (or plain
//	                directory) dir; repeatable
//
// # Exit codes
//
//	0  no failing break and no new name left to accept
//	1  at least one failing break, or a new unmarked name of a Stable package
//	   that api-new.txt does not list
//	2  usage error, or a git, module resolution, parse or type-check error
//
// # What is a break
//
// Failing kinds: a removed package (package-removed); a removed or
// unexported identifier, method, interface method or field (removed); a
// func that became a var, a struct that became an interface and the like
// (kind); a changed func, method or interface method signature
// (signature); a method that left the value method set (receiver); a
// changed var type (type) or field type (field-type); a method added to an
// interface that types outside the package can implement (method-added); a
// changed underlying type (underlying) or alias target (alias); a struct
// that is no longer comparable (comparable); a constant's changed type
// (const-type) or value (const-value); a changed number of type parameters
// (type-params); a constraint that is tightened, or changed so that neither
// side contains the other (constraint); an interface that became sealed
// (sealed).
//
// An interface is sealed when no type outside the module can implement it:
// it has an unexported method, or an exported method whose signature names a
// type of an internal package that no public alias gives away (short of
// generics tricks).
//
// Compatible changes are listed for information: added packages,
// identifiers, methods and fields (package-added, added), a method added
// to a sealed interface (sealed-method-added), and a loosened constraint
// (constraint-loosened).
//
// Constraints are compared by type set: methods, type terms (with ~) and
// comparable. A named constraint used by a type parameter is compared by
// its definition, except that a change to an exported constraint of a
// checked package (Num) is reported once, at Num, not again at each
// function using it. A generic struct is "comparable" when it is for
// comparable type arguments, so Box[T comparable] becoming Box[T any] is
// not a break.
//
// # Experimental packages
//
// A package whose doc comment has a line starting with "Experimental:"
// (API.md, "Stability and experimental packages": the "# Status" section)
// in the OLD tree is experimental: its breaks are reported as
// "experimental (not failing)" and do not fail the check. The old tree
// decides because it is the release users built against: marking a stable
// package experimental does not excuse its breaks in the same release.
//
// # Marked names
//
// A name of a Stable package is outside the promise while its doc comment
// says so: with a line that starts "Experimental:", or with a sentence or
// paragraph that starts "Experimental:" or "Experimental.". The word in the
// middle of a sentence ("F and G are Experimental") does not count.
//
// The mark of a const or var group covers the group. A mark in the doc
// comment of one line of a group, of one field or of one interface method
// covers that line and the lines below it that have no doc comment and no
// blank line in between; a trailing comment covers its line only. A marked
// type covers what is listed under its own name (its fields, interface
// methods and methods, in any file) and its constants, but not its
// variables, the functions that return it, or the same members listed under
// an alias or a type that embeds them. A member promoted through a marked
// embedded field is marked. A mark counts when every platform that has the
// name carries it, and a package is experimental when every platform that
// has it says so.
//
// As with packages, the OLD tree decides: a break of a marked name is
// "experimental (not failing)". A method added to or changed in an interface
// that others can implement is judged by the interface's mark, because it is
// the interface that breaks. Adding a mark to a name that was released
// without one takes it out of the promise, which is a break of its own
// (demoted), also when nothing else changes; the same holds for a package
// that becomes Experimental. An api-breaks.txt line "PACKAGE: NAME: became
// Experimental — ..." allows it (NAME "-" for a package). Removing a mark,
// or a package's Experimental line, joins the name to the promise; it does
// not fail and is always listed (graduated), so read the list: a blank line
// put into a marked block does that too.
//
// # New names
//
// A name that the old tree does not have, in a Stable package, without a
// mark, is promised from the next release on. That is not left to chance:
// it fails the check until api-new.txt at the module root lists it
// (status "new"; "accepted" once listed). One line per package:
//
//	PACKAGE: NAME[, NAME...]
//
// NAME is an exported name or Type.Member for a new member of a released
// type; a new type's name covers its members. "-" accepts every new name of
// a package that is new or was Experimental in the old tree, and nothing
// else. The report ends with the lines to paste. A line that accepts
// nothing is printed as a warning, but one that names a marked name fails:
// it would not be promised. A new name that only the head of its block marks
// is printed as a note. A promoted or aliased name is left to its own
// listing when that is new and unmarked too. The lines are deleted at the
// release that ships the names, when the old tree has them.
//
// # Package status
//
// TestPackageStatus (status.go) fails when a public library package under
// radlib/ or radui/ has no status line in its package doc: a line starting
// "Stable:" or "Experimental:" (API.md, "Stability and experimental
// packages"; radlib #97). It runs with go test, not with this command.
//
// # Major version module paths
//
// A module whose path gains a major-version suffix (example.com/m to
// example.com/m/v2) is compared package for package: a trailing "/vN"
// (N >= 2) is dropped from the root module's path on both sides, for
// reported package paths and for named types in signatures alike, so
// example.com/m/web/sri at v1.1.0 is the package example.com/m/v2/web/sri.
// Reports show the path without the suffix. Required modules are treated
// the same way, so a module that moves to a dependency's next major
// version (radui-go/v2 requiring radlib-go/v2 instead of radlib-go) keeps
// the dependency's types: radlib-go/v2/image/gfx.Rect in a signature is
// the radlib-go/image/gfx.Rect of the old tree. A tree that requires two
// major versions of one module would see their packages under one path.
//
// # Allowlist
//
// api-breaks.txt at the module root lists deliberate breaks, one per line,
// in the format its header comment defines:
//
//	PACKAGE: IDENTIFIER: CHANGE — VERSION — REASON
//
// PACKAGE is the import path below the module root ("." for the root
// package). It never contains the module path or its major-version suffix:
// "radlib/web/sri", not "git.radon.win/radon/radgo/radlib/web/sri". IDENTIFIER is the exported name, Type.Method or Type.Field for
// a member, "-" for a removed package; several may be joined with " and "
// or ", ". The separators are ": " twice, then " — " (em dash with spaces);
// VERSION looks like v0.5.0. Blank lines and lines starting with "#" are
// ignored; a malformed line is an error (exit 2).
//
// A line is an API line or a behaviour-only line, told apart by its CHANGE
// text, worded the way api-breaks.txt words API breaks. It is an API line
// when CHANGE contains the word "removed", "unexported" or "renamed";
// starts with "returns " or "takes "; starts with "became ", "is now a" or
// "is now an"; or starts with at most one word and then parameter(s),
// result(s), field, type, underlying type, value, constraint, signature,
// receiver or type parameter(s) followed by is, are, changed, tightened or
// became ("exe parameter is *Step instead of *Exe"). Anything else ("zero
// means already expired ...", "a malformed value makes Run fail ...") is
// behaviour-only.
//
// An API line allows every break of its package and identifiers, of any
// kind, on every platform (CHANGE is not checked against the break); an
// API line that allows nothing is printed as a warning (it
// does not change the exit code). A behaviour-only line records a change
// the checker cannot see: it never allows a break and is never warned
// about, only counted. If a break is failing and only a behaviour-only
// line names its identifier, the report points at that line, since it is
// probably an API line worded as behaviour.
//
// # Known gaps
//
//   - A named type is compared by name where it is used; its own entry is
//     compared only when it is an exported type of a checked package. A
//     change inside an unexported type that appears in the exported API
//     (a field of an unexported struct type, say) is not reported, except
//     through promoted fields and methods, which are listed.
//   - Types of other modules are not diffed: a radlib-go change seen
//     through radui-go is a radlib-go break, reported when radlib-go is
//     checked (aliases and signatures in radui-go that name the type
//     still compare equal by name).
//   - Not reported: adding a field (breaks unkeyed composite literals),
//     adding a method or field that makes an embedding selector ambiguous,
//     and struct tag changes.
//   - Adding type parameters to a function is always a type-params break,
//     even where every call still compiles by inference.
//   - Constraints with several restricting embedded elements, or unions
//     with interface terms, are not analysed: any change to them is
//     reported as "constraint changed" (a break).
//   - Files are selected by GOOS, GOARCH and the tool's build tags only:
//     custom build tags and cgo files (CGO_ENABLED=0) are not considered.
//     Package directories reached through a symlink in the git archive are
//     skipped.
//   - API lines and behaviour-only lines are told apart by wording only,
//     so a line can be misclassified either way. A behaviour-worded line
//     that really describes an API change fails closed: it allows nothing,
//     the break fails and the report points at the line. An API-worded
//     line that really describes behaviour fails open: it allows any
//     break of the identifiers it names.
//   - Matching ignores the kind of break: an API line allows every break
//     of its package and identifiers, whatever its CHANGE says (a "takes
//     ..." line also allows the identifier's removal).
//
// DESIGN.md next to this file records why it is built this way.
package main
