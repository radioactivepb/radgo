// What the fragment shaders share. Colours are premultiplied, red first,
// in whole numbers from 0 to 255: every step rounds as gfx.Surface does.

// The compiler calls a function's result "potentially uninitialized" when
// it returns from within an if or a switch, as many here do. Every path of
// every function here returns or sets what it uses, so this is harmless.
#pragma warning(disable : 4000)

StructuredBuffer<uint> words : register(t6);
// The pages of coverage are textures of their own: an array would need an
// index that may differ between instances, which not every card can do.
Texture2D<float> atlas0 : register(t0);
Texture2D<float> atlas1 : register(t1);
Texture2D<float> atlas2 : register(t2);
Texture2D<float> atlas3 : register(t3);
Texture2D<float4> image : register(t4);
Texture2D<float4> below : register(t5); // what is on the target

// What the vertex shader gives: the same as in paint.vert.hlsl.
struct Varyings {
	float4 position : SV_Position;
	nointerpolation int2 corner : CORNER;
	nointerpolation int width : WIDTH;
	nointerpolation uint4 data : DATA; // coverage, flags, paint, more
};

static float2 fragCoord;
static int2 corner;
static int width;
static uint4 data;
static uint flags;
static int2 at; // in the rectangle

// inputs sets the globals above. Every main calls it first.
void inputs(Varyings v) {
	fragCoord = v.position.xy;
	corner = v.corner;
	width = v.width;
	data = v.data;
	flags = data.y;
	at = int2(fragCoord) - corner;
}

int2 halves(uint v) { return int2(v & 0xffffu, v >> 16); }
// Only a texture of floats has more than 1 or less than 0: an HDR window's.
uint4 fetch(Texture2D<float4> t, int2 p) { return uint4(clamp(t.Load(int3(p, 0)), 0, 1) * 255 + 0.5); }

// scale returns v*k/255, rounded.
uint4 scale(uint4 v, uint k) {
	uint4 t = v * k + 128u;
	return (t + (t >> 8)) >> 8;
}

// page returns the coverage at p in the atlas's page that the flags number.
uint page(int2 p) {
	float v;
	switch ((flags >> 6) & 3u) {
	case 0: v = atlas0.Load(int3(p, 0)); break;
	case 1: v = atlas1.Load(int3(p, 0)); break;
	case 2: v = atlas2.Load(int3(p, 0)); break;
	default: v = atlas3.Load(int3(p, 0)); break;
	}
	return uint(v * 255 + 0.5);
}

uint coverage() {
	switch (flags & 3u) {
	case 1:
		return page(halves(data.x) + at);
	case 2: {
		uint i = data.x + uint(at.y * width + at.x);
		return (words[i >> 2] >> ((i & 3u) * 8)) & 255u;
	}
	}
	return 255;
}

uint opacity() { return 255u - ((flags >> 8) & 255u); }
