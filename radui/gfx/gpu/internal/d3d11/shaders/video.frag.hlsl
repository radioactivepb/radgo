#include "common.hlsl"

// A frame of a video: image has its luma and below its chroma, Cb first.
// Package paint (video.go) lists the words.

// umulExtended and uaddCarry do what GLSL's do, which HLSL doesn't have.
void umulExtended(uint x, uint y, out uint hi, out uint lo) {
	uint x0 = x & 0xffffu, x1 = x >> 16, y0 = y & 0xffffu, y1 = y >> 16;
	uint low = x0 * y0, mid0 = x0 * y1, mid1 = x1 * y0, high = x1 * y1;
	uint middle = (low >> 16) + (mid0 & 0xffffu) + (mid1 & 0xffffu);
	hi = high + (mid0 >> 16) + (mid1 >> 16) + (middle >> 16);
	lo = x * y;
}

// As in paint.frag: numbers of 64 bits with 32 of them after the point, high
// word first.
uint2 times(uint2 a, int n) {
	uint hi, lo;
	umulExtended(a.y, uint(n), hi, lo);
	if (n < 0) hi -= a.y;
	return uint2(hi + a.x * uint(n), lo);
}

uint2 add(uint2 a, uint2 b) {
	uint lo = a.y + b.y, carry = lo < a.y ? 1u : 0u;
	return uint2(a.x + b.x + carry, lo);
}

uint2 pair(uint i) { return uint2(words[i], words[i + 1]); }
float number(uint i) { return asfloat(words[i]); }

// position returns the place in a plane along one axis, for the line at
// words[i].
uint2 position(uint i, int2 at) {
	int2 n = 2 * at + 1;
	return add(add(times(pair(i), n.x), times(pair(i + 2), n.y)), pair(i + 4));
}

// beside returns the sample d rows from p, or as many on the other side if there
// is none.
float2 beside(Texture2D<float4> plane, int2 p, int d, int2 origin, int rows) {
	int y = p.y + d;
	return plane.Load(int3(origin.x + p.x, origin.y + (y < 0 || y >= rows ? p.y - d : y), 0)).rg;
}

// texel returns a sample. Of interlaced video only each other row is shown, and
// those between are made up: radlib/video/interlace.go says how and why.
float2 texel(Texture2D<float4> plane, int2 p, int2 origin, int rows) {
	float2 own = plane.Load(int3(origin + p, 0)).rg;
	uint shown = words[data.z + 43];
	[branch] if (shown != 0 && (uint(p.y) & 1u) != shown - 1) {
		float2 close = beside(plane, p, -1, origin, rows) + beside(plane, p, 1, origin, rows);
		float2 away = beside(plane, p, -3, origin, rows) + beside(plane, p, 3, origin, rows);
		float2 other = beside(plane, p, -2, origin, rows) + beside(plane, p, 2, origin, rows);
		own = clamp((9 * close - away + 4 * own - 2 * other) / 16, 0, 1);
	}
	return own;
}

// mixed returns the four samples around a place, mixed by their weights.
float2 mixed(Texture2D<float4> plane, uint line0, uint box, int2 at) {
	uint2 u = position(line0, at), v = position(line0 + 6, at);
	int2 size = halves(words[box]), origin = halves(words[box + 1]);
	uint2 w1 = ((uint2(u.y, v.y) >> 23) + 1) >> 1, w0 = 256 - w1;
	int2 a = int2(u.x, v.x), b = clamp(a + 1, 0, size - 1);
	a = clamp(a, 0, size - 1);
	float2 top = texel(plane, a, origin, size.y) * float(w0.x) + texel(plane, int2(b.x, a.y), origin, size.y) * float(w1.x);
	float2 bottom = texel(plane, int2(a.x, b.y), origin, size.y) * float(w0.x) + texel(plane, b, origin, size.y) * float(w1.x);
	return (top * float(w0.y) + bottom * float(w1.y)) / 65536;
}

// look reads a table of 1024 numbers with linear interpolation.
float look(uint table, float i) {
	i = clamp(i, 0, 1023);
	uint k = uint(i);
	return lerp(number(table + k), number(table + min(k + 1, 1023u)), i - float(k));
}

float4 row(uint i) { return float4(number(i), number(i + 1), number(i + 2), number(i + 3)); }

float4 main(Varyings varyings) : SV_Target {
	inputs(varyings);
	uint p = data.z, v = words[p];
	int2 pixel = int2(fragCoord) + int2(int(v << 16) >> 16, int(v) >> 16);
	int taps = int(words[p + 1]);
	float3 yuv = 0;
	[loop] for (int j = 0; j < taps; j++) {
		[loop] for (int i = 0; i < taps; i++) {
			int2 q = taps * pixel + int2(i, j);
			yuv += float3(mixed(image, p + 7, p + 3, q).r, mixed(below, p + 19, p + 5, q));
		}
	}
	float4 s = float4(yuv / float(taps * taps), 1);
	float3 rgb = float3(dot(row(p + 31), s), dot(row(p + 35), s), dot(row(p + 39), s));
	uint t = words[p + 2];
	if (t != 0) {
		// Three tables follow each other: light, gain, what the screen shows.
		float gain = look(t + 1024, max(max(rgb.r, rgb.g), rgb.b));
		float3 light = float3(look(t, rgb.r), look(t, rgb.g), look(t, rgb.b)) * gain;
		uint m = t + 3072;
		rgb = float3(dot(row(m).xyz, light), dot(row(m + 3).xyz, light), dot(row(m + 6).xyz, light));
		uint curve = words[p + 44];
		if (curve != 0) { // brighter than white, for a target of floats
			float3 w = abs(rgb);
			if (curve == 1) w = w <= 0.0031308 ? 12.92 * w : 1.055 * pow(w, 1 / 2.4) - 0.055;
			else w = pow(w, 1 / 2.2);
			return float4(sign(rgb) * w, 1) * (float(scale(uint4(coverage(), 0, 0, 0), opacity()).x) / 255);
		}
		rgb = sqrt(clamp(rgb, 0, 1)) * 1023;
		rgb = float3(look(t + 2048, rgb.r), look(t + 2048, rgb.g), look(t + 2048, rgb.b));
	}
	uint4 c = uint4(clamp(rgb, 0, 255) + 0.5, 255);
	uint k = coverage(), a = opacity();
	c = (flags & 32u) != 0 ? scale(scale(c, k), a) : scale(c, scale(uint4(k, k, k, k), a).x);
	return float4(c) / 255;
}
