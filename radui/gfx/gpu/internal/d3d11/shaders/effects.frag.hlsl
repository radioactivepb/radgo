#include "common.hlsl"

// The passes of blurs, shadows and colour filters, which do what gfx does
// on the CPU. A rectangle is drawn into a texture of its own, from the
// texture "image". The paint's words say which pass it is and what it
// reads; see effects.go in package paint, which has the same layout.

static const uint gather = 0, enlarge = 1; // and the colour matrices
static const uint mirrored = 1, alphaOnly = 2, tinted = 4, overInput = 8, keepClear = 16;

int number(uint i) { return int(words[i]); }
// point is a word of HLSL's, hence the underscore.
int2 point_(uint i) { return int2(number(i), number(i + 1)); }

bool within(int2 p, int2 from, int2 to) {
	return all(p >= from) && all(p < to);
}

// What a pass reads, from the words: read once a pixel, not for each
// fetch.
static uint bits;
static int pad;
static int2 from, to, shift, heldFrom, heldTo; // the texture's first is heldFrom

// reflected brings i, which is at least -pad, into [0, n), repeating the
// pixel at the edge. Nothing that is divided here is below 0, so it is
// divided without signs.
int reflected(int i, int n) {
	int m = int(uint(i + 2 * n * (int(uint(pad) / uint(2 * n)) + 1)) % uint(2 * n));
	return m < n ? m : 2 * n - 1 - m;
}

// source returns the pixel at q. The texture can be larger than what it
// holds, so q is checked against boxes and never against the texture.
uint4 source(int2 q) {
	if ((bits & mirrored) != 0) {
		if (!within(q, from - pad, to + pad)) return uint4(0, 0, 0, 0);
		int2 n = to - from;
		q = from + int2(reflected(q.x - from.x, n.x), reflected(q.y - from.y, n.y));
	} else if (!within(q, from, to)) {
		return uint4(0, 0, 0, 0);
	}
	q -= shift; // a shadow's offset
	if (!within(q, heldFrom, heldTo)) return uint4(0, 0, 0, 0);
	uint4 c = fetch(image, q - heldFrom);
	return (bits & alphaOnly) != 0 ? c.aaaa : c;
}

// gathered averages a block of pixels, or convolves a row or column of
// them with the weights, which are whole numbers that add up to 1<<24.
uint4 gathered(uint p, int2 q) {
	int f = number(p + 15), taps = number(p + 16);
	uint4 sum = uint4(0, 0, 0, 0);
	if (taps > 0) {
		int2 dir = point_(p + 17);
		uint weight = p + 21;
		q -= dir * (taps >> 1);
		// The taps from a to z fall on what is held, inside the domain, and
		// need no checks. Only a mirrored edge has something beyond them.
		int2 lo = max(from, heldFrom + shift), hi = min(to, heldTo + shift);
		int a = 0, z = 0;
		if (within(q * (1 - dir), lo * (1 - dir), hi * (1 - dir) + dir)) {
			int2 near = (lo - q) * dir, far = (hi - q) * dir;
			a = clamp(near.x + near.y, 0, taps);
			z = clamp(far.x + far.y, a, taps);
		}
		int2 start = q - shift - heldFrom;
		[loop] for (int i = a; i < z; i++) sum += fetch(image, start + dir * i) * words[weight + uint(i)];
		if ((bits & mirrored) != 0) {
			[loop] for (int i = 0; i < taps; i++) {
				if (i == a) i = z;
				if (i < taps) sum += source(q + dir * i) * words[weight + uint(i)];
			}
		}
		if ((bits & alphaOnly) != 0) sum = sum.aaaa;
		return (sum + (1u << 23)) >> 24;
	}
	q = point_(p + 19) + q * f;
	[loop] for (int y = 0; y < f; y++)
		[loop] for (int x = 0; x < f; x++) sum += source(q + int2(x, y));
	uint n = uint(f * f);
	return (sum + n / 2) / n;
}

// enlarged scales what was gathered back up, bilinearly with 8-bit
// weights, as blurPix does. Then it may colour a shadow and put the
// input on it.
uint4 enlarged(uint p, int2 q) {
	int f = number(p + 15);
	int2 t = 2 * (q - point_(p + 16)) + 1 - f;
	// Rounded down: what is divided is above 0, so it has no sign.
	int2 i = int2(uint2(t + 65536 * f) / uint(2 * f)) - 32768;
	uint2 w = uint2(t - 2 * f * i) * (128u / uint(f));
	uint4 c;
	if (f == 1) {
		c = source(i);
	} else {
		uint4 top = source(i) * (256u - w.x) + source(i + int2(1, 0)) * w.x;
		uint4 bottom = source(i + int2(0, 1)) * (256u - w.x) + source(i + 1) * w.x;
		c = (top * (256u - w.y) + bottom * w.y + 32768u) >> 16;
	}
	if ((bits & tinted) == 0) return c;
	uint colour = words[p + 18];
	c = scale(uint4(colour >> 16, colour >> 8, colour, colour >> 24) & 255u, c.a);
	if ((bits & overInput) != 0 && within(q, point_(p + 19), point_(p + 21))) {
		uint4 d = fetch(below, q - point_(p + 19));
		c = d + scale(c, 255u - d.a);
	}
	return c;
}

// filtered runs the colour matrices on unpremultiplied values, clamping
// after each, as applyMatrices does.
uint4 filtered(uint p, int2 q) {
	uint4 c = source(q);
	if (c.a == 0 && (bits & keepClear) != 0) return uint4(0, 0, 0, 0);
	float4 v = float4(0, 0, 0, 0);
	if (c.a != 0) {
		float a = float(c.a) / 255;
		v = float4(float3(c.rgb) / 255 / a, a);
	}
	int n = number(p + 15);
	[loop] for (int k = 0; k < n; k++) {
		float4 r = float4(0, 0, 0, 0);
		[unroll] for (int row = 0; row < 4; row++) {
			uint m = p + 16 + uint(20 * k + 5 * row);
			float x = asfloat(words[m]) * v.r + asfloat(words[m + 1]) * v.g +
				asfloat(words[m + 2]) * v.b + asfloat(words[m + 3]) * v.a + asfloat(words[m + 4]);
			r[row] = x > 0 ? min(x, 1) : 0;
		}
		v = r;
	}
	return uint4(float4(v.rgb * v.a, v.a) * 255 + 0.5);
}

float4 main(Varyings v) : SV_Target0 {
	inputs(v);
	uint p = data.z;
	int2 q = int2(fragCoord) + point_(p + 2);
	bits = words[p + 1];
	from = point_(p + 4);
	to = point_(p + 6);
	heldFrom = point_(p + 8);
	heldTo = point_(p + 10);
	shift = point_(p + 12);
	pad = number(p + 14);
	uint4 c;
	switch (words[p]) {
	case gather: c = gathered(p, q); break;
	case enlarge: c = enlarged(p, q); break;
	default: c = filtered(p, q); break;
	}
	return float4(c) / 255;
}
