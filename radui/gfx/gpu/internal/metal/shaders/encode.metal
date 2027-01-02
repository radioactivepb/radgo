// encode.frag of package vulkan; common.metal goes before this file.

// The numbers that a screen needs for the light of the image's pixels. What
// the arguments are is in package device, type Encoding.
struct Encoding { uint outputs, curve; float white; };

inline float3 lightOf(float3 c, uint curve) {
	float3 v = abs(c);
	if (curve == 0) v = select(pow((v + 0.055f) / 1.055f, float3(2.4f)), v / 12.92f, v <= 0.04045f);
	else v = pow(v, float3(2.2f));
	return sign(c) * v;
}

// near rounds to what a float of 16 bits can be. Some cards cut the rest off
// instead, which would make colours darker.
inline float4 near(float4 v) { return as_type<float4>((as_type<uint4>(v) + 0x1000u) & ~0x1fffu); }

fragment float4 encode(Corner in [[stage_in]], constant Encoding &e [[buffer(1)]],
	texture2d<float, access::read> image [[texture(4)]]) {
	Pixel px = pixelOf(in);
	float4 c = image.read(uint2(halves(px.data.z) + px.at));
	if (e.outputs == 0) return c;
	if (!(c.a > 0)) return float4(0);
	float3 v = lightOf(c.rgb / c.a, e.curve) * e.white;
	if (e.outputs == 1) {
		v = float3(dot(float3(0.6274039f, 0.3292830f, 0.0433131f), v), dot(float3(0.0690973f, 0.9195404f, 0.0113623f), v),
			dot(float3(0.0163914f, 0.0880133f, 0.8955953f), v));
		v = pow(clamp(v, 0.0f, 1.0f), float3(0.1593017578125f));
		v = pow((0.8359375f + 18.8515625f * v) / (1 + 18.6875f * v), float3(78.84375f));
	}
	return near(float4(v * c.a, c.a));
}
