// Package g72x decodes the two ADPCM codecs that telephones record with:
// ITU-T G.722, 16,000 samples a second in 64 kbit/s, and ITU-T G.726 (with
// what were G.721 and G.723) of 2 to 5 bits a sample. Neither is cut into
// blocks: every sample depends on all before it, so a Stream keeps the state
// of the decoder at places behind it to seek exactly.
//
// The G.726 decoder is a translation of Sun Microsystems' code for G.721 and
// G.723, with the 16 kbit/s tables of the Recommendation added; the G.722
// decoder of Steve Underwood's public domain code, which builds on Carnegie
// Mellon's. See PROVENANCE.md.
//
// # Patents
//
// G.722 is of 1988 and G.726 of 1990: patents on them have run out. This is
// no legal advice.
package g72x
