#include "common.hlsl"

// Text with a coverage for each colour channel, in a solid colour. The card
// adds frag to the target's pixel times one less covered: lcdPainter of gfx
// where that pixel is opaque. It also draws solid colours with one coverage,
// with what paint.frag gives under source-over, so that a row of text and
// the rectangles behind it are one draw. frag is SV_Target0 and covered
// SV_Target1, the second source of the blend.

static const uint threeCoverages = 1u << 21;

// coverages returns those of the pixel's channels, red first.
uint3 coverages() {
	if ((flags & threeCoverages) == 0u) return (uint3)coverage();
	uint3 v = uint3(0, 0, 0);
	if ((flags & 3u) == 1u) {
		int2 p = halves(data.x) + int2(3 * at.x, at.y);
		[unroll] for (int i = 0; i < 3; i++) v[i] = page(p + int2(i, 0));
	} else {
		uint first = data.x + 3u * uint(at.y * width + at.x);
		[unroll] for (uint i = 0u; i < 3u; i++) v[i] = (words[(first + i) >> 2] >> (((first + i) & 3u) * 8)) & 255u;
	}
	return v;
}

// scale3 returns v*k/255, rounded, channel by channel.
uint3 scale3(uint3 v, uint3 k) {
	uint3 t = v * k + 128u;
	return (t + (t >> 8)) >> 8;
}

void main(Varyings input, out float4 frag : SV_Target0, out float4 covered : SV_Target1) {
	inputs(input);
	uint3 v = coverages();
	if (all(v == 0u)) discard;
	uint4 c = uint4(data.z >> 16, data.z >> 8, data.z, data.z >> 24) & 255u;
	uint k = opacity();
	uint3 each = scale3(v, (uint3)k);
	// The alpha is covered by the mean, which leaves an opaque one so.
	uint a = scale((uint4)c.a, scale((uint4)((v.r + v.g + v.b + 1u) / 3u), k).x).x;
	frag = float4(uint4(scale3(c.rgb, each), a)) / 255;
	covered = float4(uint4(scale3((uint3)c.a, each), a)) / 255;
}
