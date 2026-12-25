// Package cascaded lets radlib/image/svg take over what an inline SVG
// inherits from a page, without exported API in radlib/web/css/cascade. That
// package fills the variables in when it is initialised; nothing else may set
// them.
package cascaded

import "git.radon.win/radon/radgo/radlib/web/css"

// Own returns the value that a property (a longhand) has by what is said of
// the element of style (a *cascade.Style) itself: declared, or initial on an
// element without a parent. It is computed if the cascade has a Compute
// function, and otherwise as specified. ok is false if the element inherits
// the value, or if there is no such longhand.
var Own func(style any, name string) (v []css.Value, ok bool)

// Adopt has the cascade to (a *cascade.Cascade) know the custom properties
// that are registered with from, and its variables for env().
var Adopt func(to, from any)
