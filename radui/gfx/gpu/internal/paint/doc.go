// Package paint draws a gfx.Canvas on a graphics card.
//
// The CPU finds the pixels that a shape covers, with the code that
// gfx.Surface uses, and the card colours them in. The inside of a shape
// becomes a few rectangles; only the coverage of its edges is sent along.
// So a picture has the pixels that a Surface gives it. Where the card
// rounds in its own way they can be off by one level.
//
// LCD text is in colour only straight on a canvas that is Opaque, and in
// grey in its layers and other blend modes; a Surface decides that pixel by
// pixel.
//
// Shapes, paints and pictures are read when they are drawn. Whoever draws
// can change them right after, as with a Surface.
package paint
