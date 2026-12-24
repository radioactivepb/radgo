#version 450
#extension GL_GOOGLE_include_directive : require
#include "common.glsl"

// The passes of blurs, shadows and colour filters, which do what gfx does
// on the CPU. A rectangle is drawn into a texture of its own, from the
// texture "image". The paint's words say which pass it is and what it
// reads; see effects.go in package paint, which has the same layout.

const uint gather = 0, enlarge = 1; // and the colour matrices
const uint mirrored = 1, alphaOnly = 2, tinted = 4, overInput = 8, keepClear = 16;

int number(uint i) { return int(words[i]); }
ivec2 point(uint i) { return ivec2(number(i), number(i + 1)); }

bool within(ivec2 p, ivec2 from, ivec2 to) {
	return all(greaterThanEqual(p, from)) && all(lessThan(p, to));
}

// What a pass reads, from the words: read once a pixel, not for each
// fetch.
uint bits;
int pad;
ivec2 from, to, shift, heldFrom, heldTo, first;

// reflected brings i, which is at least -pad, into [0, n), repeating the
// pixel at the edge.
int reflected(int i, int n) {
	int m = (i + 2 * n * (pad / (2 * n) + 1)) % (2 * n);
	return m < n ? m : 2 * n - 1 - m;
}

// source returns the pixel at q. The texture can be larger than what it
// holds, so q is checked against boxes and never against the texture.
uvec4 source(ivec2 q) {
	if ((bits & mirrored) != 0) {
		if (!within(q, from - pad, to + pad)) return uvec4(0);
		ivec2 n = to - from;
		q = from + ivec2(reflected(q.x - from.x, n.x), reflected(q.y - from.y, n.y));
	} else if (!within(q, from, to)) {
		return uvec4(0);
	}
	q -= shift; // a shadow's offset
	if (!within(q, heldFrom, heldTo)) return uvec4(0);
	uvec4 c = fetch(image, q - first);
	return (bits & alphaOnly) != 0 ? c.aaaa : c;
}

// gathered averages a block of pixels, or convolves a row or column of
// them with the weights, which are whole numbers that add up to 1<<24.
uvec4 gathered(uint p, ivec2 q) {
	int f = number(p + 17), taps = number(p + 18);
	uvec4 sum = uvec4(0);
	if (taps > 0) {
		ivec2 dir = point(p + 19);
		q -= dir * (taps / 2);
		for (int i = 0; i < taps; i++) sum += source(q + dir * i) * words[p + 23 + uint(i)];
		return sum + (1u << 23) >> 24;
	}
	q = point(p + 21) + q * f;
	for (int y = 0; y < f; y++)
		for (int x = 0; x < f; x++) sum += source(q + ivec2(x, y));
	uint n = uint(f * f);
	return (sum + n / 2) / n;
}

// enlarged scales what was gathered back up, bilinearly with 8-bit
// weights, as blurPix does. Then it may colour a shadow and put the
// input on it.
uvec4 enlarged(uint p, ivec2 q) {
	int f = number(p + 17);
	ivec2 t = 2 * (q - point(p + 18)) + 1 - f;
	ivec2 i = (t + 65536 * f) / (2 * f) - 32768; // rounded down
	uvec2 w = uvec2(t - 2 * f * i) * uint(128 / f);
	uvec4 c;
	if (f == 1) {
		c = source(i);
	} else {
		uvec4 top = source(i) * (256 - w.x) + source(i + ivec2(1, 0)) * w.x;
		uvec4 bottom = source(i + ivec2(0, 1)) * (256 - w.x) + source(i + 1) * w.x;
		c = top * (256 - w.y) + bottom * w.y + 32768 >> 16;
	}
	if ((bits & tinted) == 0) return c;
	uint colour = words[p + 20];
	c = scale(uvec4(colour >> 16, colour >> 8, colour, colour >> 24) & 255u, c.a);
	if ((bits & overInput) != 0 && within(q, point(p + 21), point(p + 23))) {
		uvec4 d = fetch(below, q - point(p + 25));
		c = d + scale(c, 255 - d.a);
	}
	return c;
}

// filtered runs the colour matrices on unpremultiplied values, clamping
// after each, as applyMatrices does.
uvec4 filtered(uint p, ivec2 q) {
	uvec4 c = source(q);
	if (c.a == 0 && (bits & keepClear) != 0) return uvec4(0);
	vec4 v = vec4(0);
	if (c.a != 0) {
		float a = float(c.a) / 255;
		v = vec4(vec3(c.rgb) / 255 / a, a);
	}
	int n = number(p + 17);
	for (int k = 0; k < n; k++) {
		vec4 r;
		for (int row = 0; row < 4; row++) {
			uint m = p + 18 + uint(20 * k + 5 * row);
			float x = uintBitsToFloat(words[m]) * v.r + uintBitsToFloat(words[m + 1]) * v.g +
				uintBitsToFloat(words[m + 2]) * v.b + uintBitsToFloat(words[m + 3]) * v.a + uintBitsToFloat(words[m + 4]);
			r[row] = x > 0 ? min(x, 1) : 0;
		}
		v = r;
	}
	return uvec4(vec4(v.rgb * v.a, v.a) * 255 + 0.5);
}

void main() {
	uint p = data.z;
	ivec2 q = ivec2(gl_FragCoord.xy) + point(p + 2);
	bits = words[p + 1];
	from = point(p + 4), to = point(p + 6);
	heldFrom = point(p + 8), heldTo = point(p + 10);
	first = point(p + 12), shift = point(p + 14);
	pad = number(p + 16);
	uvec4 c;
	switch (words[p]) {
	case gather: c = gathered(p, q); break;
	case enlarge: c = enlarged(p, q); break;
	default: c = filtered(p, q);
	}
	frag = vec4(c) / 255;
}
