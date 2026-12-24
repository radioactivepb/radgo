// paint_lcd.frag of package vulkan; common.metal goes before this file.

// Text with a coverage for each colour channel, in a solid colour. The card
// adds frag to the target's pixel times one less covered: lcdPainter of gfx
// where that pixel is opaque. It also draws solid colours with one coverage,
// with what paint.metal gives under source-over, so that a row of text and
// the rectangles behind it are one draw.
struct Covered {
	float4 frag [[color(0), index(0)]];
	float4 covered [[color(0), index(1)]];
};

constant uint threeCoverages = 1u << 21;

// coverages returns those of the pixel's channels, red first.
inline uint3 coverages(const device uint *words, Atlas atlas, Pixel px) {
	if ((px.flags & threeCoverages) == 0u) return uint3(coverage(words, atlas, px));
	uint3 v;
	if ((px.flags & 3u) == 1u) {
		int2 p = halves(px.data.x) + int2(3 * px.at.x, px.at.y);
		for (int i = 0; i < 3; i++) v[i] = page(atlas, px.flags, p + int2(i, 0));
	} else {
		uint first = px.data.x + 3u * (uint(px.at.y) * uint(px.width) + uint(px.at.x));
		for (uint i = 0u; i < 3u; i++) v[i] = (words[(first + i) >> 2] >> (((first + i) & 3u) * 8)) & 255u;
	}
	return v;
}

// scale3 returns v*k/255, rounded, channel by channel.
inline uint3 scale3(uint3 v, uint3 k) {
	uint3 t = v * k + 128u;
	return (t + (t >> 8)) >> 8;
}

fragment Covered paint_lcd(Corner in [[stage_in]], const device uint *words [[buffer(0)]],
	texture2d<float, access::read> atlas0 [[texture(0)]], texture2d<float, access::read> atlas1 [[texture(1)]],
	texture2d<float, access::read> atlas2 [[texture(2)]], texture2d<float, access::read> atlas3 [[texture(3)]]) {
	Pixel px = pixelOf(in);
	Atlas atlas = {atlas0, atlas1, atlas2, atlas3};
	uint3 v = coverages(words, atlas, px);
	if (all(v == uint3(0))) {
		discard_fragment(); // which goes on
		return {float4(0), float4(0)};
	}
	uint4 c = uint4(px.data.z >> 16, px.data.z >> 8, px.data.z, px.data.z >> 24) & 255u;
	uint k = opacity(px.flags);
	uint3 each = scale3(v, uint3(k));
	// The alpha is covered by the mean, which leaves an opaque one so.
	uint a = scale(uint4(c.a), scale(uint4((v.r + v.g + v.b + 1u) / 3u), k).x).x;
	Covered out;
	out.frag = float4(uint4(scale3(c.rgb, each), a)) / 255;
	out.covered = float4(uint4(scale3(uint3(c.a), each), a)) / 255;
	return out;
}
