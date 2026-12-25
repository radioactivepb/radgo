// Covers the viewport with one triangle. Direct3D 12 draws a copy of a part of
// a texture with it, since that keeps the target compressed.
cbuffer Constants : register(b0) {
	float4 shift; // from a pixel of the target to one of the source: x, y
};

struct Out {
	float4 position : SV_Position;
	nointerpolation int2 shift : SHIFT;
};

Out main(uint i : SV_VertexID) {
	Out o;
	o.position = float4(i == 1 ? 3 : -1, i == 2 ? -3 : 1, 0, 1);
	o.shift = int2(shift.xy);
	return o;
}
