// Package mimeinfo tells what type of file a file is, as the desktop
// sees it: "text/x-go", "image/png" or "application/vnd.oasis.opendocument.text",
// with a description to show ("Go source code"), icon names for an icon
// theme, and the type tree ("application/x-shellscript" is a kind of
// "text/plain"). File managers use it for their type column and icons,
// editors to pick a grammar for a script with no extension, downloaders
// and chat programs to label attachments.
//
//	t, err := mimeinfo.TypeOfFile("notes/plan.md")  // "text/markdown"
//	desc := mimeinfo.Comment(t, "de")              // "Markdown-Dokument"
//	names := mimeinfo.IconNames(t)                 // for icontheme.Theme.FindAny
//	if mimeinfo.IsA(t, "text/plain") {
//		// open it in the text editor
//	}
//
// On Linux and the BSDs the answers come from the freedesktop.org
// shared-mime-info database (Shared MIME-info Database specification,
// version 0.21) that update-mime-database writes into the "mime" folder
// of each XDG data directory (see SearchPath): the weighted file name
// globs in globs2 (or globs), the content rules in magic, aliases,
// subclasses, icons, generic-icons, and the per-type XML files such as
// text/x-go.xml for the localized descriptions. The binary mime.cache
// and the source packages under packages/ are not read: the generated
// text files hold the same data, and reading the packages instead would
// skip update-mime-database's merging. A DB from Open reads the same
// files from any folders, on any system, for programs that ship their
// own database and for tests.
//
// On Windows the package-level functions use the registry instead: the
// "Content Type" and "PerceivedType" values of HKEY_CLASSES_ROOT\.ext for
// TypeOf, and the file type's friendly name for Comment. On macOS they
// use Uniform Type Identifiers through Launch Services
// (UTTypeCreatePreferredIdentifierForTag, UTTypeCopyDescription,
// UTTypeConformsTo). Both fall back to the standard library's
// mime.TypeByExtension. Neither has content rules, so a file's bytes
// only decide between text/plain and application/octet-stream there, and
// IconNames returns the names a freedesktop icon theme would use.
//
// # Guessing a type
//
// TypeOf follows the specification's recommended checking order, with
// the details of GLib's xdgmime and g_content_type_guess, so the answers
// agree with GIO's. The file name is matched against the globs: a
// whole-name glob ("Makefile") decides alone; otherwise exact-case
// matches beat case-insensitive ones, and of the "*.ext" matches the
// longest patterns are kept. One resulting type is the answer.
// Otherwise the content is sniffed: with the magic rules or, when none
// matches, as text/plain if it looks like text. As in GIO that means no
// control characters other than tab, newline and carriage return in the
// first 128 bytes, or none but those, backspace and form feed anywhere
// in the head; DEL and bytes of 0x80 and above count as text, whatever
// the encoding. A strong magic match (priority 80 or more) wins;
// otherwise the glob types, highest weight first, are tried in turn and
// the first that is (a subclass of) the sniffed type wins, so a text
// file called report.doc is not taken for a Word file and a text x.pot
// is a gettext template, not a PowerPoint template; otherwise the first
// glob type is the answer. With no glob match the answer is the sniffed
// type, or application/octet-stream when there is none. As in GIO,
// content is never taken for an application/x-desktop launcher when
// there is a file name: it is text/plain then. TypeOf never reads files;
// TypeOfFile does, returning "inode/directory" and the other inode/
// types for what is not a regular file and "application/x-zerosize" for
// an empty file, as GIO does.
//
// # Where GIO answers differently
//
// With the same database, gio differs in these cases (GLib 2.80):
//
//   - a glob-deleteall or magic-deleteall in a user's own package removes
//     the system's rules here, as the specification says; GIO, which
//     reads mime.cache, goes on using them;
//   - gio reads at most 16384 bytes of a file for the content rules,
//     TypeOfFile up to MagicSize (a little more with shared-mime-info
//     2.4);
//   - gio shows "... type" instead of a description for the types whose
//     description file is named in lower case (the macro-enabled Office
//     types);
//   - Comment, IconNames and IsA answer for the target of an alias, so
//     application/acrobat has PDF's icon where GIO offers a generic one.
//
// A type from this package has no parameters ("; charset=...") and is
// spelled as the database spells it, which is not always lower case
// ("application/vnd.ms-excel.sheet.macroEnabled.12", "audio/AMR"), so it
// can be compared with the MimeType= lists of .desktop files and
// mimeapps.list as GIO does. Media types are case-insensitive: compare
// them with strings.EqualFold or IsA, not ==. Functions that take a type
// accept parameters and any case, and resolve aliases
// ("application/x-pdf" is "application/pdf").
//
// # Limits
//
// The database files are written by other programs and are read as
// untrusted input: each file is read up to DefaultMaxFileSize, a folder's
// globs up to 65536 lines, its magic up to 16384 sections, 262144 rules
// and 32 levels of nesting, and a type's XML file up to 1 MiB. A file
// over a limit is skipped and reported by Open's error; the package-level
// functions skip it silently and use the rest. Content matching
// stops after a fixed amount of work per call, and TypeOfFile reads at
// most DefaultMaxHeadSize bytes of a file. Subclass chains are followed
// 32 levels deep, and cycles are cut.
//
// # Status
//
// Experimental: new in 0.3. The Linux side was compared with gio 2.80 on
// Ubuntu 24.04 with shared-mime-info 2.4: the types of 105,000 real files,
// devices and links, of 143,000 links giving those files names that need
// their content read, and of 390,000 names made from the database's globs
// in odd spellings; the descriptions of all 1,306 types and aliases in
// eleven languages; and IsA for 731,000 pairs. Apart from the cases listed
// under "Where GIO answers differently" the answers agree. It has not been
// compared on another distribution or database version, or on the BSDs.
// The Windows registry code has run on a Windows 11 PC for .txt, .png and
// .pdf. The macOS Uniform Type Identifier code answered for common file
// types on macOS 27, before 0.7.0. Changes to the database are noticed by
// the package-level functions within CheckInterval; a DB from Open does
// not change.
package mimeinfo
