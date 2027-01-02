#version 450
#extension GL_GOOGLE_include_directive : require
#include "common.glsl"

// A frame of a video: image has its luma and below its chroma, Cb first.
// Package paint (video.go) lists the words.

// As in paint.frag: numbers of 64 bits with 32 of them after the point, high
// word first.
uvec2 times(uvec2 a, int n) {
	uint hi, lo;
	umulExtended(a.y, uint(n), hi, lo);
	if (n < 0) hi -= a.y;
	return uvec2(hi + a.x * uint(n), lo);
}

uvec2 add(uvec2 a, uvec2 b) {
	uint carry, lo = uaddCarry(a.y, b.y, carry);
	return uvec2(a.x + b.x + carry, lo);
}

uvec2 pair(uint i) { return uvec2(words[i], words[i + 1]); }
float number(uint i) { return uintBitsToFloat(words[i]); }

// position returns the place in a plane along one axis, for the line at
// words[i].
uvec2 position(uint i, ivec2 at) {
	ivec2 n = 2 * at + 1;
	return add(add(times(pair(i), n.x), times(pair(i + 2), n.y)), pair(i + 4));
}

// beside returns the sample d rows from p, or as many on the other side if there
// is none.
vec2 beside(texture2D plane, ivec2 p, int d, ivec2 origin, int rows) {
	int y = p.y + d;
	return texelFetch(plane, origin + ivec2(p.x, y < 0 || y >= rows ? p.y - d : y), 0).rg;
}

// texel returns a sample. Of interlaced video only each other row is shown, and
// those between are made up: radlib/video/interlace.go says how and why.
vec2 texel(texture2D plane, ivec2 p, ivec2 origin, int rows) {
	vec2 own = texelFetch(plane, origin + p, 0).rg;
	uint shown = words[data.z + 43];
	if (shown == 0 || (uint(p.y) & 1u) == shown - 1) return own;
	vec2 near = beside(plane, p, -1, origin, rows) + beside(plane, p, 1, origin, rows);
	vec2 far = beside(plane, p, -3, origin, rows) + beside(plane, p, 3, origin, rows);
	vec2 other = beside(plane, p, -2, origin, rows) + beside(plane, p, 2, origin, rows);
	return clamp((9 * near - far + 4 * own - 2 * other) / 16, 0, 1);
}

// mixed returns the four samples around a place, mixed by their weights.
vec2 mixed(texture2D plane, uint line, uint box, ivec2 at) {
	uvec2 u = position(line, at), v = position(line + 6, at);
	ivec2 size = halves(words[box]), origin = halves(words[box + 1]);
	uvec2 w1 = (uvec2(u.y, v.y) >> 23) + 1 >> 1, w0 = 256 - w1;
	ivec2 a = ivec2(u.x, v.x), b = clamp(a + 1, ivec2(0), size - 1);
	a = clamp(a, ivec2(0), size - 1);
	vec2 top = texel(plane, a, origin, size.y) * float(w0.x) + texel(plane, ivec2(b.x, a.y), origin, size.y) * float(w1.x);
	vec2 bottom = texel(plane, ivec2(a.x, b.y), origin, size.y) * float(w0.x) + texel(plane, b, origin, size.y) * float(w1.x);
	return (top * float(w0.y) + bottom * float(w1.y)) / 65536;
}

// look reads a table of 1024 numbers with linear interpolation.
float look(uint table, float i) {
	i = clamp(i, 0, 1023);
	uint k = uint(i);
	return mix(number(table + k), number(table + min(k + 1, 1023u)), i - float(k));
}

vec4 row(uint i) { return vec4(number(i), number(i + 1), number(i + 2), number(i + 3)); }

void main() {
	uint p = data.z, v = words[p];
	ivec2 at = ivec2(gl_FragCoord.xy) + ivec2(int(v << 16) >> 16, int(v) >> 16);
	int taps = int(words[p + 1]);
	vec3 yuv = vec3(0);
	for (int j = 0; j < taps; j++) {
		for (int i = 0; i < taps; i++) {
			ivec2 q = taps * at + ivec2(i, j);
			yuv += vec3(mixed(image, p + 7, p + 3, q).r, mixed(below, p + 19, p + 5, q));
		}
	}
	vec4 s = vec4(yuv / float(taps * taps), 1);
	vec3 rgb = vec3(dot(row(p + 31), s), dot(row(p + 35), s), dot(row(p + 39), s));
	uint t = words[p + 2];
	if (t != 0) {
		// Three tables follow each other: light, gain, what the screen shows.
		float gain = look(t + 1024, max(max(rgb.r, rgb.g), rgb.b));
		vec3 light = vec3(look(t, rgb.r), look(t, rgb.g), look(t, rgb.b)) * gain;
		uint m = t + 3072;
		rgb = vec3(dot(row(m).xyz, light), dot(row(m + 3).xyz, light), dot(row(m + 6).xyz, light));
		uint curve = words[p + 44];
		if (curve != 0) { // brighter than white, for a target of floats
			vec3 v = abs(rgb);
			if (curve == 1) v = mix(1.055 * pow(v, vec3(1 / 2.4)) - 0.055, 12.92 * v, lessThanEqual(v, vec3(0.0031308)));
			else v = pow(v, vec3(1 / 2.2));
			frag = vec4(sign(rgb) * v, 1) * (float(scale(uvec4(coverage()), opacity()).x) / 255);
			return;
		}
		rgb = sqrt(clamp(rgb, 0, 1)) * 1023;
		rgb = vec3(look(t + 2048, rgb.r), look(t + 2048, rgb.g), look(t + 2048, rgb.b));
	}
	uvec4 c = uvec4(clamp(rgb, 0, 255) + 0.5, 255);
	uint k = coverage(), a = opacity();
	c = (flags & 32u) != 0 ? scale(scale(c, k), a) : scale(c, scale(uvec4(k), a).x);
	frag = vec4(c) / 255;
}
