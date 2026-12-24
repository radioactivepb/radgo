// One instance is a rectangle in the target's pixels. Its corners come from
// the vertex number: the only vertex data is one device.Instance for each
// instance.
struct Instance {
	uint min : INSTANCE0;
	uint max : INSTANCE1;
	uint coverage : INSTANCE2;
	uint flags : INSTANCE3;
	uint paint : INSTANCE4;
	uint more : INSTANCE5;
};
cbuffer Push : register(b0) {
	float2 target;
	float2 unused;
};

// What the fragment shaders get: the same as in common.hlsl.
struct Varyings {
	float4 position : SV_Position;
	nointerpolation int2 corner : CORNER;
	nointerpolation int width : WIDTH;
	nointerpolation uint4 data : DATA; // coverage, flags, paint, more
};

int2 signed16(uint v) { return int2(int(v << 16) >> 16, int(v) >> 16); }

Varyings main(Instance q, uint vertex : SV_VertexID) {
	int2 a = signed16(q.min), b = signed16(q.max);
	int2 p = int2((vertex & 1u) == 0 ? a.x : b.x, vertex < 2 ? a.y : b.y);
	float2 place = float2(p) / target * 2 - 1;
	Varyings o;
	// Direct3D's y goes up: pixel (0, 0) is the top left corner.
	o.position = float4(place.x, -place.y, 0, 1);
	o.corner = a;
	o.width = b.x - a.x;
	o.data = uint4(q.coverage, q.flags, q.paint, q.more);
	return o;
}
