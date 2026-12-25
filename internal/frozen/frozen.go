// Package frozen lets the graphics card's renderer in radui/gfx/gpu see
// whether the pixels of a gfx.Surface are promised to stay as they are
// (Surface.Freeze), without exported API in radlib/image/gfx. That package
// fills the variable in when it is initialised; nothing else may set it.
package frozen

// Of returns a number for the pixels that Freeze was called for last on
// surface (a *gfx.Surface), or 0 when there is no promise: Freeze wasn't
// called, or the surface was drawn on since. No other call of Freeze in this
// process gives the same number.
var Of func(surface any) uint64
