// Package qr encodes and decodes QR codes (ISO/IEC 18004, Model 2,
// versions 1 to 40).
//
// # Encoding
//
// Encode makes a code from text; an Encoder sets the version range, a
// fixed mask or an ECI marker. The text is split into numeric,
// alphanumeric and byte segments, whichever is shortest, and the
// smallest version that fits is used. A Code draws itself as an image
// (Image, for image/png), as SVG, or as text for a terminal (String),
// and Black gives each module for other renderers:
//
//	c, err := qr.Encode("https://example.com", qr.M)
//	if err != nil { ... }
//	png.Encode(w, c.Image(8)) // 8 pixels per module, quiet zone included
//
// # Decoding
//
// Decode finds a code in an image (a photo or screenshot) and reads it:
// it binarizes with a local threshold, locates the three finder
// patterns and the alignment pattern, corrects perspective, samples the
// modules and corrects errors. Rotated, tilted, inverted and mirrored
// codes are read. DecodeGrid reads modules that were located some other
// way.
//
//	r, err := qr.Decode(img)
//	if err != nil { ... }
//	fmt.Println(r.Text)
//
// Not supported: Micro QR, rMQR, structured append (the parts are read
// one at a time; joining them is up to the caller), finding more than
// one code per image, and Kanji mode when encoding (byte mode with
// UTF-8 is used instead; decoding reads Kanji segments).
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package qr
