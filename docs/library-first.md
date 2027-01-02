# Library first

When an app needs something, this decides whether it belongs in radgo or in
the app. It is the one policy for people and agents.

1. **Look before writing.** Search the [cookbook](cookbook.md), the package
   lists ([RadLib](../radlib/docs/PACKAGES.md),
   [RadUI](../radui/docs/PACKAGES.md)), then `go doc` on the likely package.
2. **Extend what is there.** A field, method or option on an existing type
   beats a new package. If the standard library has it, extend that.
3. **It goes in radgo** when another app could use it unchanged: a file
   format, a protocol, a system service, a widget.
4. **It stays in the app** when it knows the app: its data model, wording,
   commands, layout or a workaround for its own behaviour.
5. **Wait for a second use** when unsure. Keep it in the app in a file that
   imports nothing else of the app, so it can move later.
6. **A library change brings** a test that fails without it, doc comments, an
   Example for a new main use, `GOOS=darwin`, `GOOS=windows` and
   `GOARCH=386` builds, and a try in the app that asked for it (a `go.work`
   file outside both repositories; no `replace` line is committed).
7. **Apps send pull requests** to radgo. Code is not copied out of app
   repositories by radgo's side.

Standard library and radgo only, no cgo to build, and nothing Stable breaks
before 2.0 ([API.md](../API.md), [PROJECT.md](../PROJECT.md)).
