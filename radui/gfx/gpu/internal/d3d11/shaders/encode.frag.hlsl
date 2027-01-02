#include "common.hlsl"

// The numbers that a screen needs for the light of the image's pixels. What
// the arguments are is in package device, type Encoding.
cbuffer Push : register(b0) {
	float2 target;
	uint outputs, curve;
	float white;
};

float3 light(float3 c) {
	float3 v = abs(c);
	if (curve == 0) v = v <= 0.04045 ? v / 12.92 : pow((v + 0.055) / 1.055, 2.4);
	else v = pow(v, 2.2);
	return sign(c) * v;
}

// near rounds to what a float of 16 bits can be. Some cards cut the rest off
// instead, which would make colours darker.
float4 near(float4 v) { return asfloat((asuint(v) + 0x1000u) & ~0x1fffu); }

float4 main(Varyings varyings) : SV_Target0 {
	inputs(varyings);
	float4 c = image.Load(int3(halves(data.z) + at, 0));
	if (outputs == 0) return c;
	if (!(c.a > 0)) return float4(0, 0, 0, 0);
	float3 v = light(c.rgb / c.a) * white;
	if (outputs == 1) {
		v = float3(dot(float3(0.6274039, 0.3292830, 0.0433131), v), dot(float3(0.0690973, 0.9195404, 0.0113623), v),
			dot(float3(0.0163914, 0.0880133, 0.8955953), v));
		v = pow(clamp(v, 0, 1), 0.1593017578125);
		v = pow((0.8359375 + 18.8515625 * v) / (1 + 18.6875 * v), 78.84375);
	}
	return near(float4(v * c.a, c.a));
}
