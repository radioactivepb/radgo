// video.frag of package vulkan; common.metal goes before this file.

// A frame of a video: image has its luma and below its chroma, Cb first.
// Package paint (video.go) lists the words.

// As in paint.metal: numbers of 64 bits with 32 of them after the point, high
// word first.
inline uint2 times(uint2 a, int n) {
	uint hi = mulhi(a.y, uint(n)), lo = a.y * uint(n);
	if (n < 0) hi -= a.y;
	return uint2(hi + a.x * uint(n), lo);
}

inline uint2 add(uint2 a, uint2 b) {
	uint lo = a.y + b.y, carry = lo < a.y ? 1u : 0u;
	return uint2(a.x + b.x + carry, lo);
}

inline uint2 wordPair(const device uint *words, uint i) { return uint2(words[i], words[i + 1]); }
inline float number(const device uint *words, uint i) { return as_type<float>(words[i]); }

// position returns the place in a plane along one axis, for the line at
// words[i].
inline uint2 position(const device uint *words, uint i, int2 at) {
	int2 n = 2 * at + 1;
	return add(add(times(wordPair(words, i), n.x), times(wordPair(words, i + 2), n.y)), wordPair(words, i + 4));
}

// beside returns the sample d rows from p, or as many on the other side if there
// is none.
inline float2 beside(texture2d<float, access::read> plane, int2 p, int d, int2 origin, int rows) {
	int y = p.y + d;
	return plane.read(uint2(origin + int2(p.x, y < 0 || y >= rows ? p.y - d : y))).rg;
}

// texel returns a sample. Of interlaced video only each other row is shown, and
// those between are made up: radlib/video/interlace.go says how and why.
inline float2 texel(texture2d<float, access::read> plane, uint shown, int2 p, int2 origin, int rows) {
	float2 own = plane.read(uint2(origin + p)).rg;
	if (shown == 0 || (uint(p.y) & 1u) == shown - 1) return own;
	float2 close = beside(plane, p, -1, origin, rows) + beside(plane, p, 1, origin, rows);
	float2 away = beside(plane, p, -3, origin, rows) + beside(plane, p, 3, origin, rows);
	float2 other = beside(plane, p, -2, origin, rows) + beside(plane, p, 2, origin, rows);
	return clamp((9 * close - away + 4 * own - 2 * other) / 16, 0.0f, 1.0f);
}

// mixed returns the four samples around a place, mixed by their weights.
inline float2 mixed(const device uint *words, texture2d<float, access::read> plane, uint line, uint box, uint shown, int2 at) {
	uint2 u = position(words, line, at), v = position(words, line + 6, at);
	int2 size = halves(words[box]), origin = halves(words[box + 1]);
	uint2 w1 = ((uint2(u.y, v.y) >> 23) + 1) >> 1, w0 = 256 - w1;
	int2 a = int2(int(u.x), int(v.x)), b = clamp(a + 1, int2(0), size - 1);
	a = clamp(a, int2(0), size - 1);
	float2 top = texel(plane, shown, a, origin, size.y) * float(w0.x) + texel(plane, shown, int2(b.x, a.y), origin, size.y) * float(w1.x);
	float2 bottom = texel(plane, shown, int2(a.x, b.y), origin, size.y) * float(w0.x) + texel(plane, shown, b, origin, size.y) * float(w1.x);
	return (top * float(w0.y) + bottom * float(w1.y)) / 65536;
}

// look reads a table of 1024 numbers with linear interpolation.
inline float look(const device uint *words, uint table, float i) {
	i = clamp(i, 0.0f, 1023.0f);
	uint k = uint(i);
	return mix(number(words, table + k), number(words, table + min(k + 1, 1023u)), i - float(k));
}

inline float4 row(const device uint *words, uint i) {
	return float4(number(words, i), number(words, i + 1), number(words, i + 2), number(words, i + 3));
}

fragment float4 video(Corner in [[stage_in]], const device uint *words [[buffer(0)]],
	texture2d<float, access::read> atlas0 [[texture(0)]], texture2d<float, access::read> atlas1 [[texture(1)]],
	texture2d<float, access::read> atlas2 [[texture(2)]], texture2d<float, access::read> atlas3 [[texture(3)]],
	texture2d<float, access::read> image [[texture(4)]], texture2d<float, access::read> below [[texture(5)]]) {
	Pixel px = pixelOf(in);
	Atlas atlas = {atlas0, atlas1, atlas2, atlas3};
	uint p = px.data.z, v = words[p];
	int2 at = px.position + int2(int(v << 16) >> 16, int(v) >> 16);
	int taps = int(words[p + 1]);
	uint shown = words[p + 43];
	float3 yuv = 0;
	for (int j = 0; j < taps; j++) {
		for (int i = 0; i < taps; i++) {
			int2 q = taps * at + int2(i, j);
			yuv += float3(mixed(words, image, p + 7, p + 3, shown, q).r, mixed(words, below, p + 19, p + 5, shown, q));
		}
	}
	float4 s = float4(yuv / float(taps * taps), 1);
	float3 rgb = float3(dot(row(words, p + 31), s), dot(row(words, p + 35), s), dot(row(words, p + 39), s));
	uint t = words[p + 2];
	if (t != 0) {
		// Three tables follow each other: light, gain, what the screen shows.
		float gain = look(words, t + 1024, max(max(rgb.r, rgb.g), rgb.b));
		float3 light = float3(look(words, t, rgb.r), look(words, t, rgb.g), look(words, t, rgb.b)) * gain;
		uint m = t + 3072;
		rgb = float3(dot(row(words, m).xyz, light), dot(row(words, m + 3).xyz, light), dot(row(words, m + 6).xyz, light));
		uint curve = words[p + 44];
		if (curve != 0) { // brighter than white, for a target of floats
			float3 v = abs(rgb);
			if (curve == 1) v = select(1.055f * pow(v, float3(1 / 2.4f)) - 0.055f, 12.92f * v, v <= 0.0031308f);
			else v = pow(v, float3(1 / 2.2f));
			return float4(sign(rgb) * v, 1) * (float(scale(uint4(coverage(words, atlas, px)), opacity(px.flags)).x) / 255);
		}
		rgb = sqrt(clamp(rgb, 0.0f, 1.0f)) * 1023;
		rgb = float3(look(words, t + 2048, rgb.r), look(words, t + 2048, rgb.g), look(words, t + 2048, rgb.b));
	}
	uint4 c = uint4(uint3(clamp(rgb, 0.0f, 255.0f) + 0.5f), 255);
	uint k = coverage(words, atlas, px), a = opacity(px.flags);
	c = (px.flags & 32u) != 0 ? scale(scale(c, k), a) : scale(c, scale(uint4(k), a).x);
	return float4(c) / 255;
}
