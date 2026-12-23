// Package fchook gives package font/sysfont the binding of the families
// fontconfig's rules put in a pattern, which is not exported API of
// package font/fontconfig. Package fontconfig fills Substitute when it
// is initialised; nothing else may set it.
package fchook

// Substitute is fontconfig's Config.Substitute for families and lang,
// with the resulting names split by binding, each list in the
// configuration's order and without duplicates. A name bound both ways
// is strong. config is a *fontconfig.Config.
//
// fontconfig's matcher takes an installed strongly bound family first,
// whatever its languages; then a weakly bound one that supports the
// pattern's language; then any weakly bound one.
var Substitute func(config any, families []string, lang string) (strong, weak []string)
