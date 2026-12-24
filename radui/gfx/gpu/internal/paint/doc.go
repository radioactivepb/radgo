// Package paint draws a gfx.Canvas on a graphics card.
//
// The CPU finds the pixels that a shape covers, with the code that
// gfx.Surface uses, and the card colours them in. The inside of a shape
// becomes a few rectangles; only the coverage of its edges is sent along.
// So a picture has the pixels that a Surface gives it. Where the card
// rounds in its own way they can be off by one level.
//
// LCD text is in colour only straight on the canvas, and in grey in its
// layers and other blend modes. A canvas that isn't Opaque has it in colour
// where the pixels are opaque, as a Surface does, but knows only of those
// under a solid colour.
//
// Shapes, paints and pictures are read when they are drawn. Whoever draws
// can change them right after, as with a Surface.
package paint
